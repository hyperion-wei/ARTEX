import { mentionToken } from "@/lib/chat-mentions";
import type { Finding } from "@/lib/types";

// 发现页「发送到对话」的固定提示词,保存在本地,下次自动填好。
export const FINDING_CHAT_PROMPT_KEY = "artex_finding_chat_prompt";
export const DEFAULT_FINDING_CHAT_PROMPT = "请分析以下漏洞，说明成因与影响，并给出利用验证思路和修复建议：";

// 与后端 server/chat_mentions.go 的 maxChatMentions 保持一致。
export const MAX_FINDING_CHAT_MENTIONS = 10;

// composeFindingChatDraft 拼出对话草稿:固定提示词 + 漏洞 mention 引用。
// mention token 由服务端解析并附带漏洞快照,因此这里只信任 finding_id。
export function composeFindingChatDraft(prompt: string, findings: Finding[]): string {
  const refs = findings
    .filter((finding) => finding.finding_id)
    .slice(0, MAX_FINDING_CHAT_MENTIONS)
    .map((finding) =>
      mentionToken({
        kind: "finding",
        id: Number(finding.finding_id),
        label: finding.name || finding.vulnclass || "漏洞",
        description: "",
      }),
    );
  const text = prompt.trim();
  if (refs.length === 0) return text;
  return `${text}${text ? "\n\n" : ""}漏洞引用：\n${refs.join("\n")}`;
}

export function findingChatHref(draft: string): string {
  return `/chat?draft=${encodeURIComponent(draft)}`;
}

// findingChatDraftFromSearch 读取对话页 URL 里的 draft 参数(空串视为无草稿)。
export function findingChatDraftFromSearch(search: string): string | null {
  const draft = new URLSearchParams(search).get("draft");
  return draft?.trim() ? draft : null;
}
