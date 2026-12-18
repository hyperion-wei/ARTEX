package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/llmrec"
	"github.com/Autumn-27/artex/notify"
)

// settingNotifyTaskPrompt 覆盖任务通报的组稿提示词（空=内置默认）。
// 与拦截裁判提示词同一先例：走 settings 键值表，不建新表。
const settingNotifyTaskPrompt = "notify_task_prompt"

// defaultTaskNotifyPrompt 限定输出为一行纯文本：组稿结果直接进 IM 正文，
// 模型跑偏时还有一行化 + 截断兜底，但提示词先说清楚是成本最低的约束。
const defaultTaskNotifyPrompt = `你是 ARTEX 的通知文案员。根据输入的 JSON 写一句中文渗透测试开工通报，内容形如：artex对<目标>发起渗透测试，本地IP为<local_ip>。
要求：只输出这一句话本身，不超过 80 字；禁止 markdown、换行、表情符号与链接；目标无法从输入判断时用任务描述代替；本地 IP 必须原样使用 local_ip，禁止编造。
输入示例：{"target":"example.com","local_ip":"10.0.0.5","name":"官网体检","goal":"对 example.com 做全量渗透"}`

// taskNotifyPrompt 每次取用，编辑后无需重启即生效。
func (s *Server) taskNotifyPrompt() string {
	if s.m == nil || s.m.pg == nil {
		return defaultTaskNotifyPrompt
	}
	v, ok, err := s.m.pg.GetSetting(settingNotifyTaskPrompt)
	if err != nil || !ok || strings.TrimSpace(v) == "" {
		return defaultTaskNotifyPrompt
	}
	return v
}

// launchTaskNotify 在页面手动创建任务成功后调用：独立 goroutine 组稿并登记
// task_created 事件，绝不阻塞或影响建任务本身。
//
// context 必须脱离请求——请求 ctx 在响应写完即取消，而组稿是建任务的伴生副作用。
// 进程若在组稿途中退出会丢这一条事件，可接受：任务本身已持久化，通报只是便利。
// 注意 agent 的 spawn_task 子任务有意不走这里，自动化建任务不应刷屏。
func (s *Server) launchTaskNotify(t *Task, description, goal string) {
	if s.m == nil || s.m.pg == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		s.notifyTaskCreated(ctx, t, description, goal)
	}()
}

func (s *Server) notifyTaskCreated(ctx context.Context, t *Task, description, goal string) {
	// 目标优先取描述/目标里解析出的主机名（与任务播种同一函数）。
	_, host, _, ok := parseTarget(description + " " + goal)
	if !ok || host == "" {
		host = notify.OneLine(t.Name, 80)
	}
	if host == "" {
		host = notify.OneLine(description, 80)
	}
	ip := localIP()
	text := s.taskNotifyText(ctx, host, ip, t.Name, goal)
	taskID, _ := strconv.ParseInt(t.ID, 10, 64)
	if taskID <= 0 {
		log.Printf("[notify] 任务 id 非数值，渠道的 task_ids 过滤将无法命中: %s", t.ID)
	}
	// Name 放截断后的成品文案：投递历史的标题列直接取快照 Name。
	snap := notify.Snapshot{
		Kind:   notify.EventTaskCreated,
		TaskID: taskID,
		Name:   notify.OneLine(text, 40),
		Text:   text,
	}
	// 入队不共用组稿 ctx：模型可能把 10s 预算全部耗光，届时事件仍必须落库——
	// 组稿只是润色，通报本身才是承诺。
	dbCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := s.m.pg.AddNotificationEvent(dbCtx, notify.EventTaskCreated, 0, snap); err != nil {
		log.Printf("[notify] 登记任务创建通报失败 task=%s: %v", t.ID, err)
	}
}

// taskNotifyFallback 是组稿失败时的固定模板。IP 拿不到时明说「未知」——
// 编造一个地址比留空危险得多（收件人可能据此判断流量来源）。
func taskNotifyFallback(target, ip string) string {
	if ip == "" {
		ip = "未知"
	}
	return fmt.Sprintf("artex对%s发起渗透测试，本地IP为%s", target, ip)
}

// taskNotifyText 用默认 LLM 配置单次组稿；任何失败（无可用配置、网络错误、
// 超时、输出为空）都回退固定模板——组稿是润色，不该成为通报的前置条件。
func (s *Server) taskNotifyText(ctx context.Context, target, ip, name, goal string) string {
	fallback := taskNotifyFallback(target, ip)
	profile, err := s.m.pg.ActiveProfile()
	if err != nil || profile == nil {
		return fallback
	}
	prov, _, ok := s.providerForProfile(profile.ID)
	if !ok {
		return fallback
	}
	user, err := json.Marshal(map[string]string{
		"target": target, "local_ip": ip, "name": name, "goal": notify.OneLine(goal, 200),
	})
	if err != nil {
		return fallback
	}
	ctx = llmrec.WithWorker(ctx, "notify")
	text, err := streamCollectText(ctx, prov, s.taskNotifyPrompt(), string(user))
	if err != nil {
		log.Printf("[notify] 任务通报组稿失败，回退固定模板: %v", err)
		return fallback
	}
	// 模型输出属不可信内容：强制单行并限长，渲染端还会各自转义。
	if text = notify.OneLine(strings.TrimSpace(text), 200); text == "" {
		return fallback
	}
	return text
}
