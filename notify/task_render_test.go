package notify

import (
	"encoding/json"
	"strings"
	"testing"
)

// taskItem 是任务创建通报条目：无级别/类型/资产，文案在 Text。
func taskItem() Item {
	return Item{
		Kind:      EventTaskCreated,
		Text:      "artex对example.com发起渗透测试，本地IP为10.20.30.40",
		DetailURL: "https://artex.local/function/tasks/detail?id=7",
	}
}

func findingItem() Item {
	return Item{FindingID: 42, Name: "越权访问", VulnClass: "IDOR", Severity: "high", Summary: "横向越权"}
}

// 单条任务通报：标题带「任务通报」语义、正文含成品文案，绝不出现严重度徽章。
func TestMarkdownTaskSingleRendersTextWithoutSeverity(t *testing.T) {
	m := Message{Items: []Item{taskItem()}}
	title := markdownTitle(m)
	if !strings.Contains(title, "任务通报") || !strings.Contains(title, "example.com") {
		t.Fatalf("标题异常: %q", title)
	}
	body, kept := markdownBody(m, 0)
	if kept != 1 {
		t.Fatalf("kept=%d", kept)
	}
	if !strings.Contains(body, "artex对example.com发起渗透测试") {
		t.Fatalf("正文缺文案: %q", body)
	}
	for _, ban := range []string{"🟠 高危", "[high]", "**类型**", "严重"} {
		if strings.Contains(body, ban) {
			t.Errorf("任务通报不应出现漏洞排版 %q", ban)
		}
	}
	if !strings.Contains(body, "function/tasks/detail?id=7") {
		t.Error("任务通报应带任务详情回链")
	}
}

// 混合汇总：开头措辞区分漏洞数与任务数；纯漏洞批次输出必须逐字节不变。
func TestMarkdownBatchMixedWording(t *testing.T) {
	mixed := Message{Batch: true, WindowMinutes: 30, Items: []Item{findingItem(), taskItem()}}
	intro := markdownBatchIntro(mixed, mixed.Items, 2)
	if !strings.Contains(intro, "1 个漏洞、1 条任务通报") {
		t.Fatalf("混合开头异常: %q", intro)
	}
	if got := markdownTitle(mixed); !strings.HasPrefix(got, "通知汇总") {
		t.Fatalf("含任务的汇总标题应为通知汇总: %q", got)
	}
	pure := Message{Batch: true, WindowMinutes: 30, Items: []Item{findingItem()}}
	if got := markdownBatchIntro(pure, pure.Items, 1); got != "**近 30 分钟新增 1 个漏洞**\n🟠 高危 1\n\n" {
		t.Fatalf("纯漏洞批次开头必须与旧版逐字节一致: %q", got)
	}
	if got := markdownTitle(pure); got != "漏洞汇总 · 共 1 条" {
		t.Fatalf("纯漏洞批次标题必须不变: %q", got)
	}
	// 汇总行里的任务条目：带序号与文案，不带级别。
	_, kept := markdownBody(mixed, 0)
	body, _ := markdownBody(mixed, 0)
	if kept != 2 {
		t.Fatalf("kept=%d", kept)
	}
	if !strings.Contains(body, "2. **任务通报** — artex对example.com") {
		t.Fatalf("汇总行异常: %q", body)
	}
}

func TestFeishuCardTaskItem(t *testing.T) {
	card, kept := feishuCard(Message{Items: []Item{taskItem()}})
	if kept != 1 {
		t.Fatalf("kept=%d", kept)
	}
	header := card["header"].(map[string]any)
	if header["template"] != "turquoise" {
		t.Errorf("任务卡片头色应为 turquoise: %v", header["template"])
	}
	raw, _ := json.Marshal(card)
	if !strings.Contains(string(raw), "artex对example.com发起渗透测试") {
		t.Errorf("卡片缺文案: %s", raw)
	}
	if strings.Contains(string(raw), "🟠") || strings.Contains(string(raw), "高危") {
		t.Error("任务卡片不应带级别元素")
	}
}

func TestTelegramTaskRendering(t *testing.T) {
	html, kept := telegramHTML(Message{Items: []Item{taskItem()}})
	if kept != 1 || !strings.Contains(html, "任务通报") || !strings.Contains(html, "example.com") {
		t.Fatalf("单条渲染异常: %q", html)
	}
	if strings.Contains(html, "🟠") {
		t.Error("任务消息不应带严重度")
	}
	line := telegramBatchLine(taskItem(), 3)
	if line != "3. 任务通报 — artex对example.com发起渗透测试，本地IP为10.20.30.40" {
		t.Fatalf("汇总行异常: %q", line)
	}
}

func TestHTMLMailTaskItem(t *testing.T) {
	body := htmlBody(Message{Items: []Item{taskItem()}}, 0)
	if !strings.Contains(body, "任务通报") || !strings.Contains(body, "function/tasks/detail?id=7") {
		t.Fatalf("邮件正文异常: %s", body)
	}
	if strings.Contains(body, "高危") {
		t.Error("任务邮件不应渲染级别")
	}
	// 汇总形态（full=false）也要有文案。
	batch := htmlBody(Message{Batch: true, Items: []Item{findingItem(), taskItem()}}, 0)
	if !strings.Contains(batch, "1 条任务通报") || !strings.Contains(batch, "任务通报") {
		t.Fatalf("汇总邮件异常: %s", batch)
	}
}

// 通用 Webhook 默认模板：items 增 kind/text 字段，仍是合法 JSON；
// 既有字段名与结构不变，存量接收端不受影响。
func TestWebhookDefaultTemplateCarriesTaskFields(t *testing.T) {
	body, err := renderWebhookBody("", Message{Items: []Item{taskItem()}})
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Title string           `json:"title"`
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("默认模板渲染非法 JSON: %v\n%s", err, body)
	}
	if len(parsed.Items) != 1 {
		t.Fatalf("items 数量: %d", len(parsed.Items))
	}
	if got := parsed.Items[0]["kind"]; got != EventTaskCreated {
		t.Errorf("kind 字段异常: %v", got)
	}
	if got, _ := parsed.Items[0]["text"].(string); !strings.Contains(got, "example.com") {
		t.Errorf("text 字段异常: %v", got)
	}
}
