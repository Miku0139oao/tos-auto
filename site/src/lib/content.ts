/**
 * 站台內容集中在這個檔案：換文案、換數字、換連結都只動這裡。
 * 型別即是結構文件；元件只負責呈現。
 */

import stats from './db-stats.json';

const fmt = (n: number) => n.toLocaleString('en-US');

export interface NavLink {
  label: string;
  href: string;
}

export type FeatureIcon = 'sparkles' | 'blocks' | 'database' | 'merge' | 'terminal';

type FeatureBase = {
  id: string;
  icon: FeatureIcon;
  /** md 以上佔幾個欄位（3 欄網格）。 */
  span: 1 | 2 | 3;
  title: string;
  description: string;
};

export type Feature =
  | (FeatureBase & {
      visual: 'chat';
      prompt: string;
      chips: string[];
      answer: string;
      result: string;
    })
  | (FeatureBase & { visual: 'tools'; groups: { label: string; tool: string }[] })
  | (FeatureBase & { visual: 'stats'; rows: { label: string; value: string }[] })
  | (FeatureBase & { visual: 'merge'; rows: { label: string; value: string }[] })
  | (FeatureBase & {
      visual: 'install';
      steps: string[];
      command: string;
      okLine: string;
    });

export interface ShowcaseTab {
  id: string;
  label: string;
  question: string;
  tool: { name: string; input: string; meta: string };
  answerTitle: string;
  rows: { label: string; value: string }[];
  note: string;
}

export interface FaqItem {
  question: string;
  answer: string;
}

export const links = {
  repo: 'https://github.com/Miku0139oao/tos-auto',
  issues: 'https://github.com/Miku0139oao/tos-auto/issues',
  installGuide: 'https://github.com/Miku0139oao/tos-auto#建置',
  license: 'https://github.com/Miku0139oao/tos-auto/blob/master/LICENSE'
};

export const nav = {
  links: [
    { label: '功能', href: '#features' },
    { label: '展示', href: '#showcase' },
    { label: '常見問題', href: '#faq' }
  ] satisfies NavLink[],
  cta: { label: '取得專案', href: links.repo } satisfies NavLink
};

export const hero = {
  titleLead: '給 AI 的',
  titleMain: '神魔之塔攻略資料庫',
  description: `轉珠前先問 AI：這關的盾怎麼解、這隊帶誰。${fmt(stats.cards)} 張卡收在一個離線檔案，MCP 接上就查得到。`,
  proof: '純 Go 單檔 · 22 個 MCP 工具 · MIT 授權'
};

export const features: Feature[] = [
  {
    id: 'ask',
    icon: 'sparkles',
    span: 2,
    visual: 'chat',
    title: '自然語言查詢',
    description: '不用記指令。問卡、問敵技、問解卡，AI 自己挑工具。',
    prompt: '拼圖盾怎麼解？我沒有無視拼圖盾的卡。',
    chips: ['tos_search', 'tos_counters', 'tos_team_skill'],
    answer: '沒有硬解卡就先看清框形再排珠，來不及再用無視拼圖盾。',
    result: '6 張硬解卡'
  },
  {
    id: 'tools',
    icon: 'blocks',
    span: 1,
    visual: 'tools',
    title: '22 個 MCP 工具',
    description: '查詢、攻略、記憶、健檢、排行，一個 server 全包，另有 14 個 CLI 指令。',
    groups: [
      { label: '查詢', tool: 'tos_search' },
      { label: '攻略', tool: 'tos_counters' },
      { label: '記憶', tool: 'tos_remember' },
      { label: '健檢', tool: 'tos_checkup_popular' },
      { label: '排行', tool: 'tos_extreme_rank' }
    ]
  },
  {
    id: 'offline',
    icon: 'database',
    span: 1,
    visual: 'stats',
    title: '離線資料庫',
    description: `${Math.round(stats.dbSizeBytes / 1e6)} MB 的 SQLite，不連任何外部 API。`,
    rows: [
      { label: '卡片', value: fmt(stats.cards) },
      { label: '關卡', value: fmt(stats.stages) },
      { label: '敵技家族覆蓋', value: `${stats.enemyCoveragePct}%` },
      { label: '別名辭典', value: fmt(stats.aliases) }
    ]
  },
  {
    id: 'merge',
    icon: 'merge',
    span: 2,
    visual: 'merge',
    title: '隊伍技去重',
    description: '4,972 條隊伍技版本化檢索，同一條效果只回最新版。',
    rows: [
      { label: '莫莉 · 隊伍技', value: '已合併至最新版本' },
      { label: '發動條件', value: '≥ 3 個不同屬性同星主角' },
      { label: '關聯卡片', value: '肖恩 #5、鄧肯 #9、安多 #17 等 4 張' }
    ]
  },
  {
    id: 'install',
    icon: 'terminal',
    span: 3,
    visual: 'install',
    title: '三步安裝',
    description: '下載、建庫、掛 MCP。不用 Node，不用 Docker。',
    steps: ['取得執行檔', '建立資料庫', '接上 MCP'],
    command: 'claude mcp add tos-copilot -- tos-tool mcp',
    okLine: '✓ tos-copilot 已連線 · 22 個工具就緒'
  }
];

export const showcase: ShowcaseTab[] = [
  {
    id: 'card',
    label: '查卡片',
    question: '莫莉的隊伍技是什麼？',
    tool: { name: 'tos_team_skill', input: '莫莉', meta: '命中 1 張卡 · 5 張相關' },
    answerTitle: '莫莉 · 隊伍技',
    rows: [
      { label: '發動條件', value: '≥ 3 個不同屬性的同星主角' },
      { label: '效果', value: '回復力 1.5 倍' },
      { label: '相關卡片', value: '肖恩 #5、鄧肯 #9、男爵奈寶尼 #13、暗修導士安多 #17' }
    ],
    note: '5,489 筆別名辭典，用暱稱也查得到。'
  },
  {
    id: 'counter',
    label: '找解卡',
    question: '拼圖盾怎麼解？我沒有無視拼圖盾的卡。',
    tool: { name: 'tos_counters', input: '拼圖盾', meta: '6 張硬解卡' },
    answerTitle: '拼圖盾 · 硬解',
    rows: [
      { label: '硬解卡', value: '#2184、#2425、#2634 等 6 張' },
      { label: '沒有硬解時', value: '先看清框形與位置再排珠；來不及再用無視拼圖盾收尾' }
    ],
    note: '敵技家族覆蓋 93.8%，先歸類再找解。'
  },
  {
    id: 'rank',
    label: '看通關隊伍',
    question: '「為歌姬獻上喝采」目前誰通了？',
    tool: { name: 'tos_extreme_rank', input: '為歌姬獻上喝采', meta: '146 隊通關紀錄' },
    answerTitle: '為歌姬獻上喝采 · 極限通關',
    rows: [
      { label: '1', value: '碇真嗣與EVA初號機 · 2 隊' },
      { label: '2', value: '激濤獅心‧奎內塞' },
      { label: '3', value: '琉彩晶結‧尼祿' }
    ],
    note: '只收真實通關隊伍，不是推薦模板。'
  }
];

export const showcaseNote = '全部離線完成；資料庫 schema 10，最後抓取 2026-12-10。';

export const faqs: FaqItem[] = [
  {
    question: '需要連網才能用嗎？',
    answer: '不用。只有第一次用 tos-scraper --full 建庫要連網（約 10–20 分鐘），之後全在本機跑。'
  },
  {
    question: '資料從哪裡來？',
    answer: '神魔維基、tos-tools、巴哈姆特和健檢中心。清洗後寫進 SQLite，同一條技能只留最新版。'
  },
  {
    question: '需要 Node 或 Docker 嗎？',
    answer: '不用。tos-auto 是純 Go 的單一執行檔，資料庫就是一個檔案，複製就能跑。'
  },
  {
    question: '支援哪些 Agent？',
    answer: '支援 MCP 的都能用：Claude Code、Cursor、Codex、VS Code，指令一樣。'
  },
  {
    question: '授權可以商用嗎？',
    answer: '可以，程式碼 MIT。資料著作權屬各來源網站，照它們的條款走。'
  }
];

export const cta = {
  title: '裝起來，開始問。',
  description: '下載、建庫、掛 MCP；資料留在你自己的機器上。',
  primary: { label: '取得專案', href: links.repo } satisfies NavLink,
  secondary: { label: '安裝說明', href: links.installGuide } satisfies NavLink
};

export const footerMeta = '© 2026 tos-auto · MIT 授權 · 資料庫 schema 10 · 最後抓取 2026-12-10';

export const siteName = 'tos-auto';
