import type { ChatMessage, ConversationSummary } from './types.js';

function pad2(n: number): string {
  return String(n).padStart(2, '0');
}

/**
 * Format an RFC3339 timestamp into a compact relative label:
 * "今天 HH:mm", "昨天 HH:mm", or "M/D" / "YYYY/M/D".
 */
export function formatRelativeDate(isoString: string, now: Date = new Date()): string {
  if (!isoString) return '';
  const ts = Date.parse(isoString);
  if (Number.isNaN(ts)) return '';

  const date = new Date(ts);
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const startOfTarget = new Date(date.getFullYear(), date.getMonth(), date.getDate());
  const dayDiff = Math.round((startOfToday.getTime() - startOfTarget.getTime()) / 86_400_000);
  const hhmm = `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;

  if (dayDiff === 0) return `今天 ${hhmm}`;
  if (dayDiff === 1) return `昨天 ${hhmm}`;
  if (date.getFullYear() === now.getFullYear()) {
    return `${date.getMonth() + 1}/${date.getDate()}`;
  }
  return `${date.getFullYear()}/${date.getMonth() + 1}/${date.getDate()}`;
}

/**
 * Normalize and sort GET /api/conversations response newest-first, capped at 50 entries.
 */
export function normalizeConversations(payload: unknown): ConversationSummary[] {
  const list =
    payload && typeof payload === 'object' && Array.isArray((payload as { conversations?: unknown }).conversations)
      ? (payload as { conversations: unknown[] }).conversations
      : [];

  const cleaned: ConversationSummary[] = [];
  const seen = new Set<string>();

  for (const raw of list) {
    if (!raw || typeof raw !== 'object') continue;
    const item = raw as Record<string, unknown>;
    const id = typeof item.id === 'string' ? item.id.trim() : '';
    if (!id || seen.has(id)) continue;
    seen.add(id);

    const rawTitle = typeof item.title === 'string' ? item.title.replace(/\s+/g, ' ').trim() : '';
    const created_at = typeof item.created_at === 'string' ? item.created_at : '';
    const updated_at = typeof item.updated_at === 'string' && item.updated_at ? item.updated_at : created_at;
    const archived_at =
      typeof item.archived_at === 'string' && item.archived_at ? item.archived_at : undefined;

    cleaned.push({
      id,
      title: rawTitle || '未命名對話',
      created_at,
      updated_at,
      archived_at
    });
  }

  cleaned.sort((a, b) => {
    const ta = Date.parse(a.archived_at || a.updated_at || a.created_at) || 0;
    const tb = Date.parse(b.archived_at || b.updated_at || b.created_at) || 0;
    return tb - ta;
  });

  return cleaned.slice(0, 50);
}

/**
 * Map GET /api/conversations/{id}.messages into ChatMessage[],
 * preserving only text user/assistant turns and dropping tool/unknown messages.
 */
export function mapConversationMessages(
  rawMessages: unknown,
  startId: number
): { messages: ChatMessage[]; nextId: number } {
  if (!Array.isArray(rawMessages)) {
    return { messages: [], nextId: startId };
  }

  let nextId = startId;
  const result: ChatMessage[] = [];

  for (const raw of rawMessages) {
    if (!raw || typeof raw !== 'object') continue;
    const item = raw as Record<string, unknown>;
    const role = item.role;
    if (role !== 'user' && role !== 'assistant') continue;
    if (typeof item.content !== 'string') continue;

    const text = item.content.trim();
    if (!text) continue;

    result.push({
      id: nextId++,
      role,
      text
    });
  }

  return { messages: result, nextId };
}
