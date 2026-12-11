// 行銷頁的即時數據：伺服器以 systemd timer（固定週期）重新產生
// /generated/live.json，前端每次載入只抓一次；檔案不存在或失敗時
// 元件沿用建置時 db-stats.json 的快照值，不會退回即時查詢。
import type { SiteStats } from './content.js';

export interface LiveExtremeLeader {
  name: string;
  teams: number;
}

export interface LiveExtreme {
  stage_id: number;
  stage_name: string;
  teams: number;
  leaders: LiveExtremeLeader[];
}

export const live = $state<{ stats: SiteStats | null; extreme: LiveExtreme | null }>({
  stats: null,
  extreme: null
});

let started = false;

export async function loadLive(): Promise<void> {
  if (started) return;
  started = true;
  try {
    const res = await fetch('/generated/live.json', { headers: { Accept: 'application/json' } });
    if (!res.ok) return;
    const data = (await res.json()) as { stats?: SiteStats; extreme?: LiveExtreme };
    if (data.stats && typeof data.stats.cards === 'number' && typeof data.stats.aliases === 'number') {
      live.stats = data.stats;
    }
    if (data.extreme && Array.isArray(data.extreme.leaders) && data.extreme.leaders.length > 0) {
      live.extreme = data.extreme;
    }
  } catch {
    // 保持建置快照。
  }
}
