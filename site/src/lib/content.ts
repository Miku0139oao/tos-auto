/**
 * 站台內容集中在這個檔案：文案、統計數字與連結皆由此輸出。
 * 型別即是結構文件；元件只負責呈現。
 */

import stats from './db-stats.json';

const fmt = (n: number) => n.toLocaleString('en-US');

/**
 * SiteStats 是行銷頁顯示的資料庫統計。建置時取自 db-stats.json；執行時若
 * /generated/live.json（伺服器固定週期以 tos-tool site-stats 產生）存在且
 * 較新，元件會改用即時值，其餘情況沿用建置快照。
 */
export interface SiteStats {
  cards: number;
  skills: number;
  stages: number;
  waves: number;
  aliases: number;
  teamSkills: number;
  enemyCoveragePct: number;
  dbSizeBytes: number;
  schemaVersion: string;
  scrapeFullAt: string;
  forumLastCrawlAt?: string;
}

export const bakedStats: SiteStats = stats;
const snapshotDate = (s: SiteStats) => s.scrapeFullAt.slice(0, 10);
const dbSizeMbOf = (s: SiteStats) => Math.round(s.dbSizeBytes / 1e6);

export interface NavLink {
  label: string;
  href: string;
}

export type FeatureIcon = 'sparkles' | 'blocks' | 'database' | 'merge';

type FeatureBase = {
  id: string;
  icon: FeatureIcon;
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
  | (FeatureBase & {
      visual: 'tools';
      groups: { label: string; count: number; tools: string[] }[];
    })
  | (FeatureBase & {
      visual: 'stats';
      rows: { label: string; value: string }[];
    })
  | (FeatureBase & {
      visual: 'merge';
      confirmedLabel: string;
      confirmedValue: string;
      rows: { label: string; value: string }[];
    });

export interface InstallStep {
  step: number;
  title: string;
  hint: string;
  command: string;
}

export interface InstallClient {
  id: string;
  label: string;
  hint: string;
  code: string;
}

export interface ShowcaseTab {
  id: string;
  label: string;
  question: string;
  tool: { name: string; input: string; meta: string };
  answerTitle: string;
  rows: { label: string; value: string }[];
  image?: { src: string; lightSrc?: string; alt: string; width: number; height: number };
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
  license: 'https://github.com/Miku0139oao/tos-auto/blob/master/LICENSE',
  mcpEndpoint: 'https://tos-ai.app/mcp',
  account: 'https://tos-ai.app/account',
  login: 'https://tos-ai.app/login',
  register: 'https://tos-ai.app/account/register'
};

export const nav = {
  links: [
    { label: '功能', href: '/#features' },
    { label: '展示', href: '/#showcase' },
    { label: '線上 MCP / 安裝', href: '/#install' },
    { label: '常見問題', href: '/#faq' },
    { label: 'AI 對話', href: 'https://chat.tos-ai.app/' },
    { label: '帳號中心', href: links.account }
  ] satisfies NavLink[],
  cta: { label: '取得專案', href: links.repo } satisfies NavLink
};

export const heroDescription = (s: SiteStats) =>
  `轉珠前先問 AI：這關的盾怎麼解、這隊帶誰。${fmt(s.cards)} 張卡片與 ${fmt(s.stages)} 個關卡每週更新——可直接連線託管遠端 MCP 服務（tos-ai.app/mcp）免建庫開問，或編譯純 Go 執行檔本機離線查詢與輸出圖卡。`;

export const hero = {
  titleLead: '給 AI 的',
  titleMain: '神魔之塔攻略資料庫',
  description: heroDescription(bakedStats),
  proof: `託管遠端 MCP（tos-ai.app/mcp） · 本機 SQLite 單庫（22 工具） · 純 Go 無 CGO · MIT 授權`,
  attributes: [
    { name: '水', color: '#38bdf8' },
    { name: '火', color: '#fb923c' },
    { name: '木', color: '#4ade80' },
    { name: '光', color: '#facc15' },
    { name: '暗', color: '#c084fc' }
  ],
  preview: {
    image: 'generated/card-2770.svg',
    lightImage: 'generated/card-2770-light.svg',
    alt: 'tos-tool image 生成的染香綺狐 ‧ 妲己攻略圖卡（#2770，木屬性妖精類，含三圍、雙主動技、隊長技與隊伍技）',
    width: 900,
    height: 1760,
    command: 'tos-tool image card 妲己',
    caption: '離線確定性 SVG'
  }
};

export const featuresFor = (s: SiteStats): Feature[] => [
  {
    id: 'ask',
    icon: 'sparkles',
    visual: 'chat',
    title: '自然語言查詢',
    description: '不用背指令或官方用語。問敵技機制、問硬解卡或版面解法，AI 會自己挑選工具交叉查證。',
    prompt: '五屬盾缺一屬會回血嗎？怎麼解最穩？',
    chips: ['tos_enemy_skills', 'tos_counters', 'tos_find_cards_by_tag'],
    answer: '缺任一屬敵人回復 10% HP；可用「五屬心版面」一次湊齊五色，或帶無視多屬盾成員直接擊破。',
    result: '5 類解盾對策'
  },
  {
    id: 'tools',
    icon: 'blocks',
    visual: 'tools',
    title: '22 個 MCP 工具',
    description: '涵蓋圖鑑、解盾、極限排行、社群語料、健檢與記憶，另有 18 個本機 CLI 指令。',
    groups: [
      {
        label: '圖鑑檢索',
        count: 6,
        tools: [
          'tos_search',
          'tos_get_card',
          'tos_get_skill',
          'tos_get_stage',
          'tos_list_stages',
          'tos_enemy_skills'
        ]
      },
      {
        label: '攻略解盾',
        count: 4,
        tools: ['tos_counters', 'tos_find_cards_by_tag', 'tos_team_skill', 'tos_render_image']
      },
      {
        label: '社群排行',
        count: 6,
        tools: [
          'tos_extreme_rank',
          'tos_extreme_refresh',
          'tos_forum_search',
          'tos_forum_get',
          'tos_forum_refresh',
          'tos_terms'
        ]
      },
      {
        label: '健檢記憶',
        count: 6,
        tools: [
          'tos_checkup_profile',
          'tos_checkup_rank',
          'tos_checkup_popular',
          'tos_remember',
          'tos_recall',
          'tos_db_stats'
        ]
      }
    ]
  },
  {
    id: 'offline',
    icon: 'database',
    visual: 'stats',
    title: '離線資料庫',
    description: `${dbSizeMbOf(s)} MB 本機 SQLite 單庫（schema ${s.schemaVersion}），查詢時不連任何外部 API。`,
    rows: [
      { label: '卡片', value: fmt(s.cards) },
      { label: '關卡', value: fmt(s.stages) },
      { label: '敵技家族覆蓋', value: `${s.enemyCoveragePct}%` },
      { label: '別名辭典', value: fmt(s.aliases) }
    ]
  },
  {
    id: 'merge',
    icon: 'merge',
    visual: 'merge',
    title: '隊伍技去重',
    description: `${fmt(s.teamSkills)} 條隊伍技版本化檢索，相同內容只回傳一筆並附帶共用卡片清單（also_on）。`,
    confirmedLabel: '代表卡 · 大賢者 ‧ 莫莉 #2846',
    confirmedValue: '已合併 10 張共用卡',
    rows: [
      { label: '發動條件', value: '≥ 3 個主角煉化或幻化成員' },
      { label: '隊伍效果', value: '三圍基值 1.5 倍、進場 CD -3' },
      { label: '共用成員 (also_on)', value: '遺憾奔赴 ‧ 莫莉 #2847、龍焰英雄 ‧ 肖恩 #2848 等 9 張' }
    ]
  }
];

export const features = featuresFor(bakedStats);

export const showcaseFor = (s: SiteStats): ShowcaseTab[] => [
  {
    id: 'card',
    label: '查卡片',
    question: '莫莉的隊伍技是什麼？',
    tool: { name: 'tos_team_skill', input: '莫莉 #1', meta: '命中 1 張卡 · 共 5 張同系列' },
    answerTitle: '莫莉 #1 · 初代主角隊伍技',
    rows: [
      { label: '發動條件', value: '≥ 3 個不同屬性、相同星數的「主角」系列角色' },
      { label: '效果', value: '回復力基值提升，最大 1.5 倍' },
      { label: '同系列卡片', value: '莫莉 #1、肖恩 #5、鄧肯 #9、男爵奈寶尼 #13、暗修導士安多 #17' }
    ],
    note: `${fmt(s.aliases)} 筆別名辭典，打角色暱稱或舊名也查得到。`
  },
  {
    id: 'counter',
    label: '找解卡',
    question: '拼圖盾怎麼解？我沒有無視拼圖盾的卡。',
    tool: { name: 'tos_counters', input: '拼圖盾', meta: '6 張硬解卡 ＋ 軟解策略' },
    answerTitle: '拼圖盾（指定形狀盾）· 解盾對策',
    rows: [
      {
        label: '硬解代表卡',
        value: '化戾金仙 ‧ 孫悟空 #2184、天元突破紅蓮螺巖 #2425、炙焰城主 ‧ 龐貝 #2634 等 6 張'
      },
      { label: '替代標籤', value: '固定版面配合框形 / 排珠手動拼框 / 延長轉珠時間' },
      {
        label: '軟解思路',
        value: '先看清框形與位置再排珠；剋屬或強化拼圖需同時滿足屬性與強化'
      }
    ],
    note: `敵技家族覆蓋 ${s.enemyCoveragePct}%，先歸類機制再反查可用標籤。`
  },
  {
    id: 'rank',
    label: '通關排行',
    question: '「為歌姬獻上喝采」目前誰通了？',
    tool: { name: 'tos_extreme_rank', input: '為歌姬獻上喝采', meta: '146 隊通關紀錄' },
    answerTitle: '為歌姬獻上喝采 地獄級 · 熱門隊長排行',
    rows: [
      { label: '#1 碇真嗣與EVA初號機', value: '2 隊' },
      { label: '#2 激濤獅心 ‧ 奎內塞', value: '2 隊' },
      { label: '#3 琉彩晶結 ‧ 尼祿', value: '2 隊' }
    ],
    note: '直接統計巴哈「通關隊長彙整」真實投稿，不是電腦生成的推薦模板。'
  },
  {
    id: 'image',
    label: '圖卡輸出',
    question: '幫我把「拼圖盾」整理成一張可直接貼進攻略的圖卡。',
    tool: { name: 'tos_render_image', input: 'enemy · 拼圖盾', meta: '確定性 SVG · 900×911' },
    answerTitle: '拼圖盾 · 敵技攻略圖卡（本機 CLI / MCP 生成）',
    rows: [],
    image: {
      src: 'generated/enemy-1c11aaf6.svg',
      lightSrc: 'generated/enemy-1c11aaf6-light.svg',
      alt: 'tos-tool image 生成的拼圖盾敵技圖卡，列出效果、機制說明與硬解/軟解對策',
      width: 900,
      height: 911
    },
    note: '支援角色、敵技、關卡三種圖卡，可加 --png 轉為點陣圖方便貼上社群或筆記。'
  }
];

export const showcase = showcaseFor(bakedStats);

export const showcaseNoteFor = (s: SiteStats) =>
  `以上資料與圖卡皆離線完成；資料庫 schema ${s.schemaVersion}，全量快照 ${snapshotDate(s)}。`;

export const showcaseNote = showcaseNoteFor(bakedStats);

export const installSection = {
  title: '線上託管 MCP 或本機自建',
  description:
    '想要零建置立刻使用可直接申請帳號接入遠端 MCP（https://tos-ai.app/mcp）；想完全離線或輸出圖卡，也可編譯純 Go 單檔在本機執行；背包健檢遠端與本機皆可使用（遠端於帳號中心綁定後查自己的背包，popular 免綁定）。',
  hosted: {
    badge: 'Streamable HTTP · 每週自動同步',
    title: '遠端託管 MCP 服務（免建庫・立即可用）',
    subtitle:
      '提供 18 個線上查詢與個人筆記工具（管理員 23 個；私人筆記依帳號完全隔離，共用知識層唯讀）；支援 Passkey 無密碼、Discord OAuth 與密碼登入，並附近 30 日用量統計與來源 IP 活動日誌。',
    endpointLabel: 'MCP 端點 URL（Authorization: Bearer tos_…）',
    endpoint: links.mcpEndpoint,
    steps: [
      '以免邀請碼的開放註冊（Discord 一鍵或帳號密碼）至帳號註冊頁完成建帳並保存恢復碼。',
      '在帳號中心建立具名 API Token（預設 90 天或可選 30／365 天與永久有效）。',
      '依照帳號中心內建的 5 家 Client 範本（Claude Code / Codex / Cursor / Antigravity / oh-my-pi）貼上端點與 Token。'
    ],
    primaryCta: { label: '開啟帳號中心 / 管理 Token', href: links.account },
    secondaryCta: { label: '登入（Passkey / Discord）', href: links.login },
    note: '註：SVG/PNG 圖卡生成（tos_render_image）需本機渲染環境，僅於本機 CLI / stdio MCP 提供；個人健檢（tos_checkup_profile／tos_checkup_rank／tos_checkup_popular）已於遠端 MCP 提供，profile／rank 需先在帳號中心綁定且僅限本人，popular 免綁定。'
  },
  roles: [
    { name: 'tos-scraper', role: '維基爬蟲，建立與更新 data/tos.db' },
    { name: 'tos-tool', role: '離線 CLI 查詢、SVG 生圖、stdio MCP 與遠端 HTTP server（serve）' },
    { name: 'tos-copilot', role: '掛載在 AI Client 裡的 MCP 伺服器名稱' }
  ],
  steps: [
    {
      step: 1,
      title: '編譯兩個執行檔',
      hint: '純 Go（modernc.org/sqlite，無 CGO）；Windows 輸出檔名加上 .exe',
      command:
        'go build -o bin/tos-scraper ./cmd/scraper\ngo build -o bin/tos-tool ./cmd/tos-tool'
    },
    {
      step: 2,
      title: '建立本機資料庫',
      hint: '首次全量抓取約 10–20 分鐘；日後每週改執行 ./bin/tos-scraper --incremental 即可',
      command: './bin/tos-scraper --full'
    }
  ] satisfies InstallStep[],
  step3: {
    step: 3,
    title: '接上你的 AI Client',
    hint: '把路徑換成實際專案目錄；Windows 請使用含 .exe 的絕對路徑'
  },
  clients: [
    {
      id: 'claude',
      label: 'Claude Code',
      hint: '在專案目錄執行一次即可註冊 stdio MCP：',
      code: 'claude mcp add --transport stdio tos-copilot -- /path/to/tos-auto/bin/tos-tool mcp'
    },
    {
      id: 'codex',
      label: 'Codex',
      hint: '寫入 ~/.codex/config.toml：',
      code: `[mcp_servers.tos-copilot]\ncommand = "/path/to/tos-auto/bin/tos-tool"\nargs = ["mcp"]`
    },
    {
      id: 'cursor',
      label: 'Cursor / 其他',
      hint: '寫入 .cursor/mcp.json 或 .mcp.json：',
      code: `{\n  "mcpServers": {\n    "tos-copilot": {\n      "command": "/path/to/tos-auto/bin/tos-tool",\n      "args": ["mcp"]\n    }\n  }\n}`
    }
  ] satisfies InstallClient[],
  okLine: 'tos-copilot 已連線 · 22 個 MCP 工具就緒'
};

export const faqs: FaqItem[] = [
  {
    question: '有提供免自己建庫的遠端 MCP 服務嗎？',
    answer:
      '有的，本專案於 https://tos-ai.app/mcp 提供託管 Streamable HTTP MCP 服務（免邀請碼，支援 Discord OAuth、Passkey 無密碼登入與密碼＋恢復碼）。登入 https://tos-ai.app/account 建立 API Token 後即可直接連進 Claude Code、Codex CLI、Cursor、Antigravity 與 oh-my-pi，資料庫每週自動同步維基、隊伍技與巴哈攻略，並隔離每位使用者的私人筆記與提供使用／IP 日誌。'
  },
  {
    question: '需要連網才能用嗎？遠端版和本機版差在哪？',
    answer:
      '若使用本機編譯版，只有首次 tos-scraper --full 建庫（約 10–20 分鐘）與後續更新資料時需連網，日常查詢與生圖全在本機離線完成，共提供全部 22 個工具（含攻略圖卡渲染與個人健檢中心）。遠端託管版提供 18 個查詢與記憶工具（管理員 23 個），免建庫即可直接用；圖卡渲染因運算資源僅限本機，健檢已放上遠端——profile／rank 於帳號中心綁定後查自己的背包，popular 免綁定。'
  },
  {
    question: '資料從哪裡來？會不會抓到重複或過時技能？',
    answer:
      '資料整合自神魔之塔繁體中文維基、tos-tools（蒼曜）、巴哈姆特攻略板與官方健檢中心。入庫前會做 CJK 斷詞與版本化去重，同一條隊伍技只回傳最新版本並標註共用成員。'
  },
  {
    question: '需要安裝 Node 或 Docker 嗎？支援哪些 AI 工具？',
    answer:
      '不用。編譯後的 tos-scraper 與 tos-tool 都是無外部依賴的 Go 執行檔，搭配單一 data/tos.db 即可運作。任何支援標準 MCP stdio 的工具都能接入，包含 Claude Code、Codex、Cursor、Antigravity 與 VS Code。'
  },
  {
    question: '程式碼與資料授權可以商用嗎？',
    answer:
      '本專案程式碼採 MIT 授權，可自由使用與修改；遊戲資料與社群內容的著作權仍歸神魔維基（CC BY-SA）與各原討論串作者所有，重製或公開散布資料時請遵守各來源授權並註明出處。'
  }
];

export const cta = {
  title: '現在就接入，開始問。',
  description:
    '直接前往帳號中心以 Discord 或帳號密碼註冊並取得遠端 MCP Token；或下載純 Go 原始碼，在自己的機器上完整離線建庫與自架服務。',
  primary: { label: '前往帳號中心（遠端 MCP）', href: links.account } satisfies NavLink,
  secondary: { label: 'GitHub 原始碼與自建文件', href: links.repo } satisfies NavLink
};

export const footerMetaFor = (s: SiteStats) =>
  `© 2026 tos-auto · MIT 授權 · 資料庫 schema ${s.schemaVersion} · 快照 ${snapshotDate(s)}`;

export const footerMeta = footerMetaFor(bakedStats);

export const siteName = 'tos-auto';
