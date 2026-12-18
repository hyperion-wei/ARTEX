package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/notify"
)

func TestTaskNotifyFallbackText(t *testing.T) {
	if got := taskNotifyFallback("example.com", "10.20.30.40"); got != "artex对example.com发起渗透测试，本地IP为10.20.30.40" {
		t.Fatalf("模板文案异常: %q", got)
	}
	if got := taskNotifyFallback("example.com", ""); !strings.HasSuffix(got, "本地IP为未知") {
		t.Fatalf("空 IP 应写明未知: %q", got)
	}
}

func TestLocalIPLooksLikeIPv4(t *testing.T) {
	ip := localIP()
	if ip == "" {
		t.Skip("当前环境取不到可路由 IPv4（无默认路由的 CI 允许缺席）")
	}
	if strings.Contains(ip, ":") || strings.HasPrefix(ip, "127.") {
		t.Fatalf("localIP 返回了回环或 IPv6: %q", ip)
	}
}

// 组稿路径在 ctx 已过期的情况下必须走兜底模板——它同时覆盖了
// 「无 LLM 配置」与「模型超时」两类失败：都不该让事件登记不了。
func TestTaskNotifyTextFallsBackOnFailure(t *testing.T) {
	f := newNotifyFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 立刻过期，任何网络调用都会失败
	got := f.s.taskNotifyText(ctx, "target.example.com", "10.0.0.9", "t", "g")
	if want := "artex对target.example.com发起渗透测试，本地IP为10.0.0.9"; got != want {
		t.Fatalf("应回退固定模板，得到: %q", got)
	}
}

// 端到端：task_created 事件 → fan-out 门控（开关关/开）→ 真发 HTTP。
func TestNotifyTaskCreatedDelivery(t *testing.T) {
	f := newNotifyFixture(t)
	offHook := newFakeWebhook(t)
	offID := f.createChannel(t, map[string]any{
		"name":   "不订阅任务通报",
		"kind":   notify.KindDingTalk,
		"config": map[string]any{"webhook": offHook.URL},
	})
	onHook := newFakeWebhook(t)
	onID := f.createChannel(t, map[string]any{
		"name":   "订阅任务通报",
		"kind":   notify.KindDingTalk,
		"config": map[string]any{"webhook": onHook.URL},
		"filter": map[string]any{"on_task_created": true, "min_severity": "critical"},
	})

	text := "artex对target.example.com发起渗透测试，本地IP为10.1.2.3"
	snap := notify.Snapshot{Kind: notify.EventTaskCreated, TaskID: f.taskID, Name: notify.OneLine(text, 40), Text: text}
	if _, err := f.pg.AddNotificationEvent(context.Background(), notify.EventTaskCreated, 0, snap); err != nil {
		t.Fatalf("登记事件失败: %v", err)
	}
	f.deliver(t, onID, "http://artex.local")

	// 开关关的渠道不得有 task_created 投递（min_severity=critical 也不该拦住它）。
	// 注意不给 offID 跑 stepRealtime——fan-out 是全局的，它会连带把别家用例
	// 积压的漏洞投递发出去，干扰「接收端 0 条」这类断言（与既有
	// TestNotifyStatusChangeSuppressedByDefault 同一手法）。
	var n int
	if err := f.pg.QueryRow(`SELECT count(*) FROM notification_deliveries d
JOIN notification_events e ON e.id = d.event_id
WHERE d.channel_id=$1 AND e.kind=$2`, offID, notify.EventTaskCreated).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("未订阅任务通报的渠道收到 %d 条投递", n)
	}
	if offHook.count() != 0 {
		t.Fatalf("未订阅渠道的接收端收到了 %d 条消息", offHook.count())
	}

	if onHook.count() == 0 {
		t.Fatal("订阅渠道没有收到消息")
	}
	body, err := json.Marshal(onHook.last(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"任务通报", "target.example.com", "10.1.2.3"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("收到的消息缺 %q: %s", want, body)
		}
	}
	// 回链必须指向任务详情而不是漏洞详情（哨兵 finding_id=0 不能出现在 URL 里）。
	full := markdownText(t, onHook.last(t))
	if !strings.Contains(full, fmt.Sprintf("function/tasks/detail?id=%d", f.taskID)) {
		t.Errorf("任务通报应回链任务详情: %q", full)
	}
	if strings.Contains(full, "function/findings/detail?id=0") {
		t.Errorf("任务通报误用了漏洞回链: %q", full)
	}
}

// notifyTaskCreated 同步跑完整登记路径。ctx 预先取消强制走兜底模板：
// 开发库里配着真实 LLM 配置，测试不能依赖也不该触发真实模型调用。
func TestNotifyTaskCreatedEnqueuesEvent(t *testing.T) {
	f := newNotifyFixture(t)
	task := &Task{ID: strconv.FormatInt(f.taskID, 10), Name: "直达用例"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.s.notifyTaskCreated(ctx, task, "http://direct-target.example.com 全量渗透", "拿shell")

	var kind string
	var findingID int64
	var snapRaw []byte
	err := f.pg.QueryRow(`SELECT kind, finding_id, snapshot FROM notification_events
WHERE kind=$1 AND (snapshot->>'task_id')::bigint = $2 ORDER BY id DESC LIMIT 1`,
		notify.EventTaskCreated, f.taskID).Scan(&kind, &findingID, &snapRaw)
	if err != nil {
		t.Fatalf("没有登记 task_created 事件: %v", err)
	}
	if findingID != 0 {
		t.Fatalf("任务事件的 finding_id 应为哨兵 0，得到 %d", findingID)
	}
	var snap notify.Snapshot
	if err := json.Unmarshal(snapRaw, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.TaskID != f.taskID || snap.Name == "" {
		t.Fatalf("快照字段异常: %+v", snap)
	}
	if want := taskNotifyFallback("direct-target.example.com", localIP()); snap.Text != want {
		t.Fatalf("兜底文案异常:\n got %q\nwant %q", snap.Text, want)
	}
	if len([]rune(snap.Name)) > 40 {
		t.Fatalf("Name 截断失效: %q", snap.Name)
	}
}
