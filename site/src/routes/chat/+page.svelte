<script lang="ts">
  import { onMount, tick } from 'svelte';
  import ArchiveRestore from 'lucide-svelte/icons/archive-restore';
  import ArrowUp from 'lucide-svelte/icons/arrow-up';
  import Check from 'lucide-svelte/icons/check';
  import ChevronDown from 'lucide-svelte/icons/chevron-down';
  import CircleAlert from 'lucide-svelte/icons/circle-alert';
  import Copy from 'lucide-svelte/icons/copy';
  import Download from 'lucide-svelte/icons/download';
  import History from 'lucide-svelte/icons/history';
  import ImagePlus from 'lucide-svelte/icons/image-plus';
  import ListChecks from 'lucide-svelte/icons/list-checks';
  import LoaderCircle from 'lucide-svelte/icons/loader-circle';
  import LogIn from 'lucide-svelte/icons/log-in';
  import MessageSquare from 'lucide-svelte/icons/message-square';
  import Plus from 'lucide-svelte/icons/plus';
  import RotateCcw from 'lucide-svelte/icons/rotate-ccw';
  import Sparkles from 'lucide-svelte/icons/sparkles';
  import Square from 'lucide-svelte/icons/square';
  import Trash2 from 'lucide-svelte/icons/trash-2';
  import Wrench from 'lucide-svelte/icons/wrench';
  import X from 'lucide-svelte/icons/x';
  import { buttonVariants } from '#lib/components/ui/button/index.js';
  import ChatMarkdown from '#lib/chat/ChatMarkdown.svelte';
  import ConversationHistory from '#lib/chat/ConversationHistory.svelte';
  import ToolsPlayground from '#lib/chat/ToolsPlayground.svelte';
  import { mapConversationMessages, normalizeConversations } from '#lib/chat/history.js';
  import { partitionAssistantContent } from '#lib/chat/markdown.js';
  import '#lib/chat/chat-scroll.css';
  import type {
    AskDone,
    AskImage,
    Attachment,
    ChatMessage,
    ConversationDetailMessage,
    ConversationSummary,
    GeneratedCard,
    Meta,
    StarterPrompt,
    ToolInfo
  } from '#lib/chat/types.js';

  const starterPrompts: StarterPrompt[] = [
    { category: '機制判讀', text: '首消同種盾跟 29+ Combo 要怎麼一起解？' },
    { category: '關卡敵技', text: '幫我查「為歌姬獻上喝采」每一波的敵技與應對。' },
    { category: '背包組隊', text: '用我的背包排出可以打這關的隊伍。' },
    { category: '圖卡生成', text: '幫我生成「尼祿」的攻略圖卡。' }
  ];

  const followUpChips = [
    '幫我查這個關卡的敵技與先攻',
    '用我的背包調整更穩的替代隊員',
    '把這套打法生成攻略圖卡',
    '整理成每層精簡手順表'
  ];

  const convStorageKey = 'tosai.chat.conversation';
  const maxImages = 2;
  const maxImageBytes = 5 * 1024 * 1024;
  const maxImageSourceBytes = 25 * 1024 * 1024;
  // 解碼炸彈防線：像素數與位元組數無關，小檔也可能帶巨大尺寸。
  const maxImagePixels = 40_000_000;
  // PNG 截圖在 ≤1.5 MB 時保留無損格式，避免文字被 JPEG 壓糊。
  const maxPngKeepBytes = 1.5 * 1024 * 1024;
  // 弱網優化：上傳前縮圖（長邊 ≤1600px、JPEG q0.82），並以 watchdog 偵測
  // 靜默卡死的連線（行動網路換手時 TCP 可能很久都不報錯）。
  const maxImageDim = 1600;
  const compressQuality = 0.82;
  const requestWarnMs = 15_000;
  const streamWarnMs = 20_000;
  const requestAbortMs = 90_000;
  const streamAbortMs = 100_000;
  // 伺服器持有的回合（可續傳串流）：turn id 來自 /api/ask 回應的 X-Turn-Id
  // 標頭，斷線後以最後事件序號接回；頁面重新載入則由 sessionStorage 接回。
  const turnStorageKey = 'tosai.chat.turn';
  const resumeDelays = [600, 1200, 2500, 4000, 6000];
  // 伺服器每 15 秒送一次 keepalive；25 秒沒有任何位元組視為本次連線停滯。
  const resumeIdleMs = 25_000;
  const persistedTurnMaxAgeMs = 9 * 60_000;
  // 用戶端與伺服器時鐘的容忍偏差（會再以回應的 Date 標頭校正）：比對
  // 歷史訊息時間戳時，只接受回合開始前後這個範圍內的訊息，避免把上一次
  // 相同提問的舊訊息當成本回合的。
  const recoveryClockSkewMs = 10_000;
  const runeElements = ['水', '火', '木', '光', '暗'] as const;

  let tab: 'chat' | 'tools' = $state('chat');
  let metaState: 'loading' | 'ready' | 'error' = $state('loading');
  let metaError = $state('');
  let meta: Meta | null = $state(null);

  let messages: ChatMessage[] = $state([]);
  let nextId = 1;
  let conversationId = $state('');
  let pendingNewConversation = $state(false);
  let requestsLeft: number | null = $state(null);
  let input = $state('');
  let sending = $state(false);
  let streamingMessageId: number | null = $state(null);
  let conversationArchived = $state(false);
  let attachments: Attachment[] = $state([]);
  let attachmentError = $state('');
  let nextAttachmentId = 1;
  // 圖片解碼是 async：以序列佇列＋回合 epoch 避免競態（送出時附件尚未解完、
  // 切換對話後舊圖片落進新對話、兩個批次同時突破 2 張上限）。
  let preparingCount = $state(0);
  let prepareTask: Promise<void> = Promise.resolve();
  let attachmentsEpoch = 0;
  // 圖片解碼完成前按 Enter 時，讓送出行為等待解碼，而不是漏掉圖片。
  let sendGate = false;
  // 每輪串流／每次切換對話遞增；舊回合的 finally 與 recovery 只在 epoch
  // 未變時才能改寫共享狀態，避免蓋掉使用者已開始的新回合。切換對話只在
  // 真正成功時才遞增（失敗的導覽不能讓仍在串流的回合失去 recovery）。
  let turnEpoch = 0;
  // 使用者是否按了「停止產生」；watchdog 中止不算，recovery 要能分辨。
  let stopRequested = false;
  // 進度顯示：每秒更新時鐘（只驅動計時文字，不含思維內容）。
  let nowTick = $state(Date.now());
  let clockTimer: ReturnType<typeof setInterval> | undefined;
  let clockEpoch = 0;
  let online = $state(true);
  let isComposing = $state(false);
  let copiedMessageId: number | null = $state(null);

  let abortController: AbortController | null = null;
  let detailAbortController: AbortController | null = null;
  // 目前串流所屬的伺服器回合 id：停止鈕與切換對話用它呼叫 cancel；
  // 中止 HTTP 串流不再等於停止伺服器上的生成。
  let activeTurnId: string | null = null;
  // 頁面重新載入後可接回的進行中回合（sessionStorage，分頁內有效）。
  interface PersistedTurn {
    turnId: string;
    lastSeq: number;
    prompt: string;
    conversationId: string;
    startedAt: number;
    updatedAt: number;
    /** 原提問帶圖片：圖片不持久化，續接失敗時不能讓「重新送出」靜默丟圖。 */
    images?: boolean;
    /** 回合開始前已知的對話 id：新對話回合用它認出「這次建立的那一筆」。 */
    knownConvIds?: string[];
  }
  // 串流事件狀態：lastSeq 是最後收到的事件序號，同頁續傳時作為 after 參數。
  interface StreamState {
    lastSeq: number;
    onSeq?: (seq: number) => void;
  }
  let persistedTurn: PersistedTurn | null = null;
  let persistSavedAt = 0;
  // 離線掛載時等待恢復連線的監聽器（onMount cleanup 要移除）。
  let resumeOnOnline: (() => void) | null = null;
  // 標頭未到時按下停止：先等 /api/ask 回應帶回 turn id 再 cancel，
  // 這段時間內沒有 id 可用；超過短暫寬限才直接中止連線。
  let stopAbortTimer: ReturnType<typeof setTimeout> | undefined;
  // 計時器屬於哪一輪（turnEpoch）：舊回合的 finally 不能清掉新回合的。
  let stopAbortTimerEpoch = -1;
  let messagesViewport: HTMLDivElement | undefined = $state();
  let composerTextarea: HTMLTextAreaElement | undefined = $state();
  let fileInput: HTMLInputElement | undefined = $state();
  let copyTimer: ReturnType<typeof setTimeout> | undefined;

  let historyOpen = $state(false);
  let historyTab: 'active' | 'archived' = $state('active');
  let historyState: 'idle' | 'loading' | 'ready' | 'error' = $state('idle');
  let historyError = $state('');
  let conversations: ConversationSummary[] = $state([]);
  let archivedHistoryState: 'idle' | 'loading' | 'ready' | 'error' = $state('idle');
  let archivedHistoryError = $state('');
  let archivedConversations: ConversationSummary[] = $state([]);
  let loadingConversationId = $state('');
  let mutatingConversationId = $state('');
  let confirmingBannerDelete = $state(false);
  let conversationLoadError = $state('');
  let failedConversationId = $state('');
  let historyNotice = $state('');
  let historyActionError = $state('');

  let toolsState: 'idle' | 'loading' | 'ready' | 'error' = $state('idle');
  let toolsError = $state('');
  let tools: ToolInfo[] = $state([]);
  let selectedTool: ToolInfo | null = $state(null);
  let toolArgs = $state('{}');
  let toolOutput = $state('');
  let toolError = $state('');
  let toolRunning = $state(false);

  const canSend = $derived(
    metaState === 'ready' &&
      Boolean(meta?.logged_in || meta?.allow_anonymous) &&
      !meta?.login_required
  );
  const canUseTools = $derived(Boolean(meta?.logged_in || meta?.allow_anonymous_playground));
  const maxChars = $derived(meta?.max_message_chars || 4000);
  const charCount = $derived(input.length);
  const charRatio = $derived(maxChars > 0 ? charCount / maxChars : 0);
  const hasComposerContent = $derived(Boolean(input.trim()) || attachments.length > 0);

  onMount(() => {
    // 元件卸載後非同步流程必須停手：cleanup 只 abort 當下的 controller，
    // 續接流程之後才建立的 controller 沒有東西會中止它。
    let disposed = false;
    let restoredId = '';
    try {
      const saved = localStorage.getItem(convStorageKey);
      if (saved) {
        conversationId = saved;
        restoredId = saved;
      }
    } catch {
      // Storage unavailable (private mode or sandboxed frame).
    }

    online = typeof navigator === 'undefined' ? true : navigator.onLine;
    const onOnline = () => (online = true);
    const onOffline = () => (online = false);
    const onWindowKeydown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && historyOpen && window.matchMedia('(max-width: 1023px)').matches) {
        closeHistory();
      }
    };
    window.addEventListener('online', onOnline);
    window.addEventListener('offline', onOffline);
    window.addEventListener('keydown', onWindowKeydown);

    loadMeta();
    void loadConversations();
    // 重新載入頁面時，進行中的回合還活在伺服器上（事件日誌保留到完成後
    // 10 分鐘）：等歷史載入後把串流接回去，而不是讓回覆憑空消失。
    const restoredTurn = readPersistedTurn();
    // 先把紀錄放進記憶體：續接還沒開始前（例如歷史載入中）若使用者先送出
    // 新訊息而被 busy 拒絕，位移／還原邏輯才看得到這筆仍在跑的回合。
    if (restoredTurn) persistedTurn = restoredTurn;
    void (async () => {
      if (restoredId) {
        await fetchConversationDetail(restoredId, { silentNotFound: true });
        if (disposed) return;
        // 使用者在歷史載入期間開始切換對話：等這次導覽有結果再續接，
        // 否則續接會先啟動，導覽成功時反過來取消剛接回的回合。
        const waitStart = Date.now();
        while (!disposed && loadingConversationId && Date.now() - waitStart < 20_000) {
          await new Promise((resolve) => setTimeout(resolve, 200));
        }
        if (disposed) return;
      }
      if (disposed || !restoredTurn || sending) return;
      const resumeEpoch = turnEpoch;
      const tryResume = () => {
        if (disposed || sending || turnEpoch !== resumeEpoch) return;
        // 續接前再確認紀錄還在（歷史載入期間可能因對話刪除、切換或被
        // 新回合接手而改變）。導覽失敗時 conversationId 不變，續接照常；
        // 導覽成功換到別的對話時，resumePersistedTurn 的守衛會跳過（保留
        // 紀錄，遇 busy 或回到該對話時還能接回）。
        const current = readPersistedTurn();
        if (!current || current.turnId !== restoredTurn.turnId) return;
        void resumePersistedTurn(current);
      };
      if (typeof navigator !== 'undefined' && !navigator.onLine) {
        // 離線：等連線恢復再續接，避免一整串注定失敗的嘗試。
        resumeOnOnline = () => {
          if (resumeOnOnline) window.removeEventListener('online', resumeOnOnline);
          resumeOnOnline = null;
          if (disposed) return;
          tryResume();
        };
        if (disposed) return;
        window.addEventListener('online', resumeOnOnline);
        return;
      }
      tryResume();
    })();
    return () => {
      disposed = true;
      abortController?.abort();
      detailAbortController?.abort();
      if (resumeOnOnline) window.removeEventListener('online', resumeOnOnline);
      resumeOnOnline = null;
      clearStopAbortTimer();
      clearInterval(clockTimer);
      clearTimeout(copyTimer);
      window.removeEventListener('online', onOnline);
      window.removeEventListener('offline', onOffline);
      window.removeEventListener('keydown', onWindowKeydown);
    };
  });

  $effect(() => {
    input;
    const el = composerTextarea;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 176)}px`;
  });

  function pushMessage(msg: ChatMessage): ChatMessage {
    messages.push(msg);
    return messages[messages.length - 1];
  }

  // pushProgress 只記錄隱私安全的狀態標籤（伺服器 status 事件＋用戶端里程碑），
  // 不含思維內容或工具參數；相鄰重複標籤會去重。
  function pushProgress(answer: ChatMessage, text: string) {
    const label = text.trim();
    if (!label) return;
    const log = answer.progress ?? (answer.progress = []);
    if (log.length && log[log.length - 1].text === label) return;
    log.push({ text: label, at: Date.now() });
    if (log.length > 20) log.splice(0, log.length - 20);
  }

  function rememberConversation(id: string) {
    conversationId = id;
    try {
      if (id) localStorage.setItem(convStorageKey, id);
      else localStorage.removeItem(convStorageKey);
    } catch {
      // Ignore storage errors.
    }
  }

  // readPersistedTurn 取出重新載入前正在串流的回合（過期或損毀就丟棄）。
  function readPersistedTurn(): PersistedTurn | null {
    try {
      const raw = sessionStorage.getItem(turnStorageKey);
      if (!raw) return null;
      const parsed = JSON.parse(raw) as PersistedTurn;
      if (!parsed || typeof parsed.turnId !== 'string' || !parsed.turnId) return null;
      if (!Number.isFinite(parsed.updatedAt) || Date.now() - parsed.updatedAt > persistedTurnMaxAgeMs) {
        return null;
      }
      return {
        turnId: parsed.turnId,
        lastSeq: Number.isFinite(parsed.lastSeq) && parsed.lastSeq > 0 ? parsed.lastSeq : 0,
        prompt: typeof parsed.prompt === 'string' ? parsed.prompt : '',
        conversationId: typeof parsed.conversationId === 'string' ? parsed.conversationId : '',
        startedAt: Number.isFinite(parsed.startedAt) ? parsed.startedAt : Date.now(),
        updatedAt: parsed.updatedAt,
        images: parsed.images === true ? true : undefined,
        knownConvIds: Array.isArray(parsed.knownConvIds)
          ? parsed.knownConvIds.filter((v): v is string => typeof v === 'string' && Boolean(v))
          : undefined
      };
    } catch {
      return null;
    }
  }

  function savePersistedTurn(entry: PersistedTurn) {
    entry.updatedAt = Date.now();
    try {
      sessionStorage.setItem(turnStorageKey, JSON.stringify(entry));
    } catch {
      // Storage unavailable (private mode or sandboxed frame).
    }
  }

  function clearPersistedTurn() {
    persistedTurn = null;
    persistSavedAt = 0;
    try {
      sessionStorage.removeItem(turnStorageKey);
    } catch {
      // Storage unavailable.
    }
  }

  // normalizePromptText 剝掉伺服器附加的圖片標記，對位歷史前先處理，
  // 否則含圖提問永遠比不中、續接時會重複插入使用者訊息。
  function normalizePromptText(text: string): string {
    return text.replace(/\n?\[attached image:[^\]]*\]/gi, '').trim();
  }

  // serverClockSkew 以回應的 Date 標頭估算伺服器與本機的時鐘差
  // （毫秒，伺服器較快為正）：歷史訊息的 created_at 是伺服器時間，
  // 不能直接和用戶端的 Date.now() 相減。
  function serverClockSkew(res: Response): number {
    const serverNow = Date.parse(res.headers.get('date') || '');
    return Number.isFinite(serverNow) ? serverNow - Date.now() : 0;
  }

  // trackTurnSeq 記住最後事件序號，斷線或重新載入後從這裡續傳；
  // 寫入 sessionStorage 以 500ms 節流，避免每個 delta 都做一次序列化。
  // 只更新同一回合的紀錄：另一個回合（例如 busy 的請求）不能覆寫。
  function trackTurnSeq(seq: number, turnId: string | null) {
    if (!turnId || !persistedTurn || persistedTurn.turnId !== turnId) return;
    if (!(seq > 0)) return;
    persistedTurn.lastSeq = seq;
    const now = Date.now();
    if (now - persistSavedAt >= 500) {
      persistSavedAt = now;
      savePersistedTurn(persistedTurn);
    }
  }

  // cancelServerTurn 明確停止伺服器上的回合：串流已與生成解耦，
  // 中止 HTTP 連線不會停止生成，只有 cancel 端點會。
  function cancelServerTurn(id: string) {
    void fetch(`/api/ask/${encodeURIComponent(id)}/cancel`, {
      method: 'POST',
      headers: {
        // 伺服器要求 POST 帶 application/json；無 body 的 fetch 不會自帶
        // Content-Type，會被回 415 讓 cancel 靜默失效。
        'Content-Type': 'application/json',
        Accept: 'application/json'
      },
      body: '{}'
    }).catch(() => {
      // 取消失敗（離線／回合已過期）不影響 UI：回合會自行走到終點。
    });
  }

  function clearStopAbortTimer() {
    clearTimeout(stopAbortTimer);
    stopAbortTimer = undefined;
    stopAbortTimerEpoch = -1;
  }

  // abortActiveTurn 中止本地的串流；有進行中回合時一併 cancel 伺服器回合。
  // 沒有進行中回合時保留持久化紀錄：掛載流程會先載入歷史再續接，這裡若清掉，
  // 弱網下第二次重新載入就失去續接機會。
  function abortActiveTurn() {
    clearStopAbortTimer();
    if (activeTurnId) {
      const turnId = activeTurnId;
      cancelServerTurn(turnId);
      activeTurnId = null;
      // 只清掉這個回合自己的續接紀錄：別的回合（例如先前失敗、仍在伺服器
      // 上跑的回合）不能被後來的請求連帶抹掉。
      if (persistedTurn?.turnId === turnId) clearPersistedTurn();
    }
    abortController?.abort();
    abortController = null;
  }

  // abandonTurn 明確放棄目前回合（新對話／封存／刪除）：一律清掉持久化紀錄。
  function abandonTurn() {
    clearStopAbortTimer();
    if (activeTurnId) {
      cancelServerTurn(activeTurnId);
      activeTurnId = null;
    }
    clearPersistedTurn();
    abortController?.abort();
    abortController = null;
  }

  async function loadMeta() {
    metaState = 'loading';
    metaError = '';
    try {
      const res = await fetch('/api/meta', { headers: { Accept: 'application/json' } });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      meta = (await res.json()) as Meta;
      metaState = 'ready';
    } catch {
      metaState = 'error';
      metaError = '目前無法載入對話服務狀態，請稍後再試。';
    }
  }

  function loginHref(): string {
    const base = meta?.login_url || '/account/login';
    if (base.includes('next=')) return base;
    const sep = base.includes('?') ? '&' : '?';
    return `${base}${sep}next=${encodeURIComponent('/chat')}`;
  }

  // iOS Safari 會忽略 data: URI 上的 download 屬性（點了沒反應）；改以 Blob
  // object URL 觸發下載（Safari 13+ 支援）。非 data: 來源維持預設行為。
  function downloadCard(event: MouseEvent, card: GeneratedCard) {
    if (!card.src.startsWith('data:')) return;
    event.preventDefault();
    try {
      const comma = card.src.indexOf(',');
      const mime = /^data:([^;]+)/.exec(card.src.slice(0, comma))?.[1] || 'application/octet-stream';
      const bin = atob(card.src.slice(comma + 1));
      const bytes = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i += 1) bytes[i] = bin.charCodeAt(i);
      const url = URL.createObjectURL(new Blob([bytes], { type: mime }));
      const a = document.createElement('a');
      a.href = url;
      a.download = card.name || 'tos-card';
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 10_000);
    } catch {
      // 解析失敗時退回開新視窗（可長按儲存），不導離目前頁面。
      window.open(card.src, '_blank');
    }
  }

  function describeError(code: string, fallback: string, retryAfter?: number): string {
    switch (code) {
      case 'login_required':
        return '這個對話空間需要登入會員帳號才能繼續，請登入後再試。';
      case 'auth_unavailable':
        return '帳號驗證服務暫時無法使用，請稍後重試或聯絡管理員。';
      case 'rate_limited':
        return retryAfter
          ? `請求過於頻繁，請於 ${retryAfter} 秒後再試。`
          : '請求過於頻繁，請稍候再試。';
      case 'quota_exceeded':
        return '今日免費詢問額度已用完，請明日再來或使用會員帳號。';
      case 'busy':
        return '伺服器目前同時處理較多請求，請稍後再試。';
      case 'timeout':
        return '查詢或模型推演逾時，請簡化問題或分次發問後重試。';
      case 'bad_request':
        return fallback || '問題內容或格式不符，請檢查後重試。';
      case 'too_many_images':
        return '每次最多只能附上 2 張圖片。';
      case 'image_too_large':
        return '單張圖片大小不可超過 5 MB。';
      case 'bad_image_type':
      case 'bad_image':
        return '圖片格式僅支援 JPG 或 PNG，請更換檔案後重試。';
      case 'model_rejected':
        return fallback || '模型無法處理這段文字或圖片內容，請調整描述後重試。';
      case 'upstream_error':
        return fallback || '推論服務暫時回應異常，請稍後重試。';
      default:
        return fallback || '發生未預期錯誤，請稍後再試。';
    }
  }

  function isViewportNearBottom(): boolean {
    if (!messagesViewport) return true;
    const remaining =
      messagesViewport.scrollHeight - messagesViewport.scrollTop - messagesViewport.clientHeight;
    return remaining <= 140;
  }

  function scrollToBottom(behavior: ScrollBehavior = 'instant', force = false) {
    if (!force && !isViewportNearBottom()) return;
    void tick().then(() => {
      if (!messagesViewport) return;
      messagesViewport.scrollTo({
        top: messagesViewport.scrollHeight,
        behavior
      });
    });
  }

  function openPicker() {
    if (!canSend || sending || attachments.length >= maxImages) return;
    fileInput?.click();
  }

  function onFilesSelected(e: Event) {
    const target = e.currentTarget as HTMLInputElement;
    if (target.files && target.files.length > 0) {
      void addFiles(target.files);
      target.value = '';
    }
  }

  function onComposerPaste(e: ClipboardEvent) {
    const items = e.clipboardData?.items;
    if (!items) return;
    const files: File[] = [];
    for (const item of items) {
      if (item.kind === 'file' && item.type.startsWith('image/')) {
        const file = item.getAsFile();
        if (file) files.push(file);
      }
    }
    if (files.length > 0) {
      e.preventDefault();
      void addFiles(files);
    }
  }

  function addFiles(files: FileList | File[]) {
    const batch = Array.from(files);
    if (!batch.length) return;
    attachmentError = '';
    // 序列化所有批次：解碼期間 attachments 還是空的，若並行處理，
    // 兩個批次會各自讀到過期長度而突破 2 張上限。
    preparingCount += batch.length;
    const epoch = attachmentsEpoch;
    prepareTask = prepareTask
      .then(() => addFilesNow(batch, epoch))
      .catch(() => {})
      .finally(() => {
        preparingCount = Math.max(0, preparingCount - batch.length);
      });
  }

  async function addFilesNow(files: File[], epoch: number) {
    for (const file of files) {
      if (epoch !== attachmentsEpoch) return; // 對話已切換／附件已送出：丟棄舊批次
      if (attachments.length >= maxImages) {
        attachmentError = `每次最多附上 ${maxImages} 張圖片。`;
        break;
      }
      if (file.type !== 'image/jpeg' && file.type !== 'image/png') {
        attachmentError = '僅支援 JPG 或 PNG 格式圖片。';
        continue;
      }
      // 原檔先擋在解碼安全上限；5 MB 是「送出」上限，壓縮後才判定，
      // 否則手機拍的 6–10 MB 照片會在縮圖前就被拒絕。
      if (file.size > maxImageSourceBytes) {
        attachmentError = '單張圖片原檔不可超過 25 MB。';
        continue;
      }
      const meta = await readImageMeta(file);
      if (meta.width && meta.height && meta.width * meta.height > maxImagePixels) {
        attachmentError = '圖片解析度過高（超過 4000 萬像素），請先縮小再上傳。';
        continue;
      }
      try {
        const prepared = await prepareImage(file, meta);
        if (prepared.blob.size > maxImageBytes) {
          attachmentError = '單張圖片壓縮後仍超過 5 MB，請換一張再試。';
          continue;
        }
        const dataUrl = await readAsDataURL(prepared.blob);
        const comma = dataUrl.indexOf(',');
        const b64 = comma >= 0 ? dataUrl.slice(comma + 1) : '';
        if (!b64) {
          attachmentError = '圖片讀取失敗，請換一張再試。';
          continue;
        }
        if (epoch !== attachmentsEpoch) return;
        attachments.push({
          id: nextAttachmentId++,
          name: file.name || 'image',
          mediaType: prepared.mediaType,
          size: prepared.blob.size,
          data: b64,
          preview: dataUrl
        });
      } catch {
        attachmentError = '圖片讀取失敗，請重試。';
      }
    }
  }

  // prepareImage 在瀏覽器端縮圖：手機原圖動輒數 MB，弱網上傳幾乎必定逾時。
  // 長邊縮到 1600px；PNG 來源先試無損（保留截圖文字與透明），太大才轉 JPEG。
  // 失敗、壓不小或已夠小則保留原檔（伺服器端仍只接受 JPG/PNG）。
  async function prepareImage(
    file: File,
    meta: ImageMeta
  ): Promise<{ blob: Blob; mediaType: 'image/jpeg' | 'image/png' }> {
    const originalType: 'image/jpeg' | 'image/png' = file.type === 'image/png' ? 'image/png' : 'image/jpeg';
    if (typeof document === 'undefined' || typeof createImageBitmap !== 'function') {
      return { blob: file, mediaType: originalType };
    }
    let bitmap: ImageBitmap | null = null;
    try {
      // 不傳 imageOrientation：各引擎對 EXIF 的預設處理不一。旋轉 90° 的方向
      // 會交換寬高，用這一點實測瀏覽器是否已轉正，沒轉就手動套方向。
      bitmap = await createImageBitmap(file);
      const bmp = bitmap;
      const srcW = bmp.width;
      const srcH = bmp.height;
      if (!srcW || !srcH) return { blob: file, mediaType: originalType };
      const swapped = meta.orientation >= 5 && meta.orientation <= 8;
      const applied =
        swapped && meta.width && meta.height ? srcW === meta.height && srcH === meta.width : true;
      const manual = swapped && !applied;
      const displayW = manual ? srcH : srcW;
      const displayH = manual ? srcW : srcH;
      const scale = Math.min(1, maxImageDim / Math.max(displayW, displayH));
      // 已夠小（尺寸在範圍內且 ≤600 KB）就不重壓：PNG 截圖保持無損。
      // 但瀏覽器沒轉正時仍要重編碼，否則方向錯誤會留在原檔裡。
      if (scale === 1 && file.size <= 600 * 1024 && !manual) {
        return { blob: file, mediaType: originalType };
      }
      const width = Math.max(1, Math.round(displayW * scale));
      const height = Math.max(1, Math.round(displayH * scale));
      const canvas = document.createElement('canvas');
      canvas.width = width;
      canvas.height = height;
      const ctx = canvas.getContext('2d');
      if (!ctx) return { blob: file, mediaType: originalType };
      ctx.imageSmoothingQuality = 'high';
      const draw = (fill: string | null) => {
        if (fill) {
          ctx.fillStyle = fill;
          ctx.fillRect(0, 0, width, height);
        }
        ctx.save();
        if (manual) {
          const dw = srcW * scale;
          const dh = srcH * scale;
          switch (meta.orientation) {
            case 5:
              ctx.transform(0, 1, 1, 0, 0, 0);
              break;
            case 6:
              ctx.translate(width, 0);
              ctx.rotate(Math.PI / 2);
              break;
            case 7:
              ctx.transform(0, -1, -1, 0, width, height);
              break;
            case 8:
              ctx.translate(0, height);
              ctx.rotate(-Math.PI / 2);
              break;
          }
          ctx.drawImage(bmp, 0, 0, dw, dh);
        } else {
          ctx.drawImage(bmp, 0, 0, width, height);
        }
        ctx.restore();
      };
      draw(null);
      if (file.type === 'image/png') {
        const png = await canvasToBlob(canvas, 'image/png');
        if (png && png.size <= maxPngKeepBytes && png.size < file.size) {
          return { blob: png, mediaType: 'image/png' };
        }
      }
      // 轉 JPEG 前鋪中性灰底（透明區不變黑、白字也看得見），再畫一次。
      draw('#808080');
      const jpeg = await canvasToBlob(canvas, 'image/jpeg', compressQuality);
      if (jpeg && jpeg.size < file.size) return { blob: jpeg, mediaType: 'image/jpeg' };
      // 壓不小：原檔在上限內就用原檔；超過 5 MB 才勉強用 JPEG 結果。
      if (file.size <= maxImageBytes) return { blob: file, mediaType: originalType };
      if (jpeg) return { blob: jpeg, mediaType: 'image/jpeg' };
      return { blob: file, mediaType: originalType };
    } catch {
      return { blob: file, mediaType: originalType };
    } finally {
      bitmap?.close?.();
    }
  }

  function canvasToBlob(canvas: HTMLCanvasElement, type: string, quality?: number): Promise<Blob | null> {
    return new Promise((resolve) => canvas.toBlob(resolve, type, quality));
  }

  type ImageMeta = { width: number | null; height: number | null; orientation: number };

  // readImageMeta 只讀檔頭（PNG IHDR／JPEG SOF＋EXIF），避免為了量尺寸而整張解碼。
  async function readImageMeta(file: File): Promise<ImageMeta> {
    try {
      const buf = new Uint8Array(await file.slice(0, 512 * 1024).arrayBuffer());
      if (file.type === 'image/png') {
        return { ...pngSize(buf), orientation: 1 };
      }
      if (file.type === 'image/jpeg') {
        return { ...jpegSize(buf), orientation: jpegOrientation(buf) };
      }
      return { width: null, height: null, orientation: 1 };
    } catch {
      return { width: null, height: null, orientation: 1 };
    }
  }

  function pngSize(buf: Uint8Array): { width: number | null; height: number | null } {
    if (buf.length < 24) return { width: null, height: null };
    if (buf[0] !== 0x89 || buf[1] !== 0x50 || buf[2] !== 0x4e || buf[3] !== 0x47) {
      return { width: null, height: null };
    }
    return {
      width: buf[16] * 0x1000000 + (buf[17] << 16) + (buf[18] << 8) + buf[19],
      height: buf[20] * 0x1000000 + (buf[21] << 16) + (buf[22] << 8) + buf[23]
    };
  }

  function jpegSize(buf: Uint8Array): { width: number | null; height: number | null } {
    let i = 2;
    while (i + 4 <= buf.length) {
      if (buf[i] !== 0xff) {
        i++;
        continue;
      }
      let marker = buf[i + 1];
      while (marker === 0xff && i + 2 < buf.length) {
        i++;
        marker = buf[i + 1];
      }
      if (marker === 0x01 || (marker >= 0xd0 && marker <= 0xd9)) {
        i += 2;
        continue;
      }
      if (marker === 0xda) break; // 掃描資料開始前未見 SOF
      const length = (buf[i + 2] << 8) | buf[i + 3];
      if (length < 2) break;
      const isSOF =
        marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc;
      if (isSOF) {
        if (i + 9 > buf.length) break;
        return {
          width: (buf[i + 7] << 8) | buf[i + 8],
          height: (buf[i + 5] << 8) | buf[i + 6]
        };
      }
      i += 2 + length;
    }
    return { width: null, height: null };
  }

  // 讀 JPEG EXIF Orientation（1–8）；找不到或非 JPEG 一律視為 1（正常方向）。
  function jpegOrientation(buf: Uint8Array): number {
    if (buf.length < 4 || buf[0] !== 0xff || buf[1] !== 0xd8) return 1;
    let i = 2;
    while (i + 4 <= buf.length) {
      if (buf[i] !== 0xff) {
        i++;
        continue;
      }
      let marker = buf[i + 1];
      while (marker === 0xff && i + 2 < buf.length) {
        i++;
        marker = buf[i + 1];
      }
      if (marker === 0x01 || (marker >= 0xd0 && marker <= 0xd9)) {
        i += 2;
        continue;
      }
      if (marker === 0xda) break;
      const length = (buf[i + 2] << 8) | buf[i + 3];
      if (length < 2) break;
      const base = i + 4;
      if (
        marker === 0xe1 &&
        base + 6 <= buf.length &&
        buf[base] === 0x45 && // "Exif\0\0"
        buf[base + 1] === 0x78 &&
        buf[base + 2] === 0x69 &&
        buf[base + 3] === 0x66 &&
        buf[base + 4] === 0x00 &&
        buf[base + 5] === 0x00
      ) {
        const tiff = base + 6;
        const little =
          buf[tiff] === 0x49 && buf[tiff + 1] === 0x49;
        const big =
          buf[tiff] === 0x4d && buf[tiff + 1] === 0x4d;
        if ((little || big) && tiff + 8 <= buf.length) {
          const u16 = (o: number) => (little ? buf[o] | (buf[o + 1] << 8) : (buf[o] << 8) | buf[o + 1]);
          const u32 = (o: number) =>
            little
              ? buf[o] + (buf[o + 1] << 8) + (buf[o + 2] << 16) + buf[o + 3] * 0x1000000
              : buf[o] * 0x1000000 + (buf[o + 1] << 16) + (buf[o + 2] << 8) + buf[o + 3];
          if (u16(tiff + 2) === 42) {
            const ifd = tiff + u32(tiff + 4);
            if (ifd + 2 <= buf.length) {
              const count = u16(ifd);
              for (let k = 0; k < count; k++) {
                const entry = ifd + 2 + k * 12;
                if (entry + 12 > buf.length) break;
                if (u16(entry) === 0x0112) {
                  const value = u16(entry + 8);
                  return value >= 1 && value <= 8 ? value : 1;
                }
              }
            }
          }
        }
      }
      i += 2 + length;
    }
    return 1;
  }

  function readAsDataURL(blob: Blob): Promise<string> {
    return new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result || ''));
      reader.onerror = () => reject(reader.error || new Error('read failed'));
      reader.readAsDataURL(blob);
    });
  }

  function removeAttachment(id: number) {
    attachments = attachments.filter((item) => item.id !== id);
    attachmentError = '';
  }

  async function sendMessage() {
    if (sendGate) return;
    if (loadingConversationId) return; // 切換對話載入中：等切換完成再送
    let text = input.trim();
    if ((!text && attachments.length === 0) || sending || metaState === 'loading') return;
    if (!online) return; // 離線橫幅已說明，避免清空輸入後才失敗
    if (!canSend) {
      pushMessage({
        id: nextId++,
        role: 'assistant',
        text: '',
        error: describeError('login_required', '')
      });
      return;
    }

    // 圖片還在解碼：等它完成再送出，避免只送出文字或漏圖。
    if (preparingCount > 0) {
      const epochAtPrepare = attachmentsEpoch;
      sendGate = true;
      try {
        await prepareTask;
      } finally {
        sendGate = false;
      }
      // 解碼期間使用者可能切換了對話、按了新對話或封存對話：附件已被清空、
      // 送出的目標也變了，不能再沿用這次的輸入啟動回合。
      if (sending || epochAtPrepare !== attachmentsEpoch || loadingConversationId) return;
      text = input.trim();
      if ((!text && attachments.length === 0) || !online) return;
    }

    const picked = attachments.slice();
    const outgoingImages: AskImage[] = picked.map((item) => ({
      media_type: item.mediaType,
      data: item.data
    }));
    const previewUrls = picked.map((item) => item.preview);

    attachmentError = '';
    input = '';
    attachmentsEpoch++;
    attachments = [];

    pushMessage({
      id: nextId++,
      role: 'user',
      text,
      images: previewUrls.length ? previewUrls : undefined
    });

    await streamAsk(text, outgoingImages);
  }

  async function retryMessage(msg: ChatMessage) {
    if (!msg.prompt && !msg.retryImages?.length) return;
    if (sending || sendGate || !online || loadingConversationId) return;
    const promptText = msg.prompt ?? '';
    const retryImgs = msg.retryImages ?? [];
    const last = messages[messages.length - 1];
    if (last && last.id === msg.id) {
      // Reuse the failed assistant slot in place so retries do not stack orphaned assistant turns.
      await streamAsk(promptText, retryImgs, msg);
      return;
    }
    msg.error = undefined;
    pushMessage({
      id: nextId++,
      role: 'user',
      text: promptText,
      images: retryImgs.map((img) => `data:${img.media_type};base64,${img.data}`)
    });
    await streamAsk(promptText, retryImgs);
  }

  async function streamAsk(text: string, outgoingImages: AskImage[], reuseAnswer?: ChatMessage) {
    sending = true;
    stopRequested = false;
    const epoch = ++turnEpoch;
    const wasNewConv = pendingNewConversation;
    pendingNewConversation = false;
    // 送出當下的對話（標頭回來前使用者可能已切換，不能到時再讀）。
    const sentConversationId = conversationId;
    // 新對話若在 done 前斷線，conversationId 還是空的；記下送出前已知的
    // 對話清單，失敗後才能從清單認出「這次新建的那一筆」。
    const knownConvIds = new Set(
      [...conversations, ...archivedConversations].map((item) => item.id)
    );

    let answer: ChatMessage;
    if (reuseAnswer) {
      reuseAnswer.text = '';
      reuseAnswer.streamTrace = undefined;
      reuseAnswer.cards = undefined;
      reuseAnswer.error = undefined;
      reuseAnswer.errorCode = undefined;
      reuseAnswer.stopped = false;
      reuseAnswer.recovered = false;
      reuseAnswer.historyDuplicateId = undefined;
      reuseAnswer.status = '連線並確認提問條件…';
      reuseAnswer.prompt = text;
      reuseAnswer.retryImages = outgoingImages.length ? outgoingImages : undefined;
      answer = reuseAnswer;
    } else {
      answer = pushMessage({
        id: nextId++,
        role: 'assistant',
        text: '',
        status: '連線並確認提問條件…',
        prompt: text,
        retryImages: outgoingImages.length ? outgoingImages : undefined
      });
    }
    const startedAt = Date.now();
    answer.startedAt = startedAt;
    answer.progress = [{ text: '已送出提問', at: startedAt }];
    nowTick = startedAt;
    const clockToken = ++clockEpoch;
    clearInterval(clockTimer);
    clockTimer = setInterval(() => {
      if (clockEpoch === clockToken) nowTick = Date.now();
    }, 1000);
    streamingMessageId = answer.id;
    scrollToBottom('smooth', true);

    abortController = new AbortController();
    const controller = abortController;
    let activeController = controller;
    // 伺服器回合：turn id 由 /api/ask 回應標頭帶回，事件序號供續傳定位。
    let turnId: string | null = null;
    // 被新回合接手、但可能還在伺服器上跑的舊回合紀錄：請求被 busy 拒絕時
    // 要還原，否則重送會讓原回合失去接回機會。
    let displacedPersisted: PersistedTurn | null = null;
    const streamState: StreamState = { lastSeq: 0, onSeq: (seq) => trackTurnSeq(seq, turnId) };
    // 上一輪助理回覆：取回歷史時用來確認拿到的是「這次的新回覆」而非舊內容。
    let priorLastAssistant = '';
    for (let i = messages.length - 1; i >= 0; i--) {
      const m = messages[i];
      if (m.id === answer.id) continue;
      if (m.role === 'assistant' && m.text.trim()) {
        priorLastAssistant = m.text.trim();
        break;
      }
    }

    // 弱網 watchdog：行動網路換手時 TCP 可能長時間不報錯，reader 會一直等；
    // 靜默 15/20 秒先提示，90/100 秒才中止（後端單回合上限 90 秒）。
    // 提示只在每階段第一次跨越門檻時寫一次，避免 aria-live 每秒朗讀。
    let watchdogReason: string | null = null;
    let warned = false;
    let phase: 'request' | 'stream' = 'request';
    let lastActivity = Date.now();
    const watchdog = setInterval(() => {
      if (watchdogReason) return;
      const idle = Date.now() - lastActivity;
      const warn = phase === 'request' ? requestWarnMs : streamWarnMs;
      const limit = phase === 'request' ? requestAbortMs : streamAbortMs;
      if (idle >= limit) {
        watchdogReason =
          phase === 'request'
            ? '連線停滯：90 秒內未收到伺服器回應，請確認網路後重試。'
            : '回覆中斷：已 100 秒沒有收到新內容，請確認網路後重試。';
        controller.abort();
        return;
      }
      if (idle >= warn && !warned) {
        warned = true;
        const warning =
          phase === 'request' ? '網路較慢，仍在等待伺服器接收…' : '網路不穩，仍在等待伺服器回應…';
        answer.status = warning;
        pushProgress(answer, warning);
      }
    }, 1000);

    let networkFailure: string | null = null;
    try {
      try {
        const body: Record<string, unknown> = { message: text };
        if (wasNewConv) {
          body.new_conversation = true;
        } else if (conversationId) {
          body.conversation_id = conversationId;
        }
        if (outgoingImages.length) body.images = outgoingImages;

        const res = await fetch('/api/ask', {
          method: 'POST',
          headers: {
            'Content-Type': 'application/json',
            Accept: 'text/event-stream'
          },
          body: JSON.stringify(body),
          signal: controller.signal
        });
        phase = 'stream';
        lastActivity = Date.now();
        pushProgress(answer, '伺服器已接收提問');

        // 伺服器持有的回合：回應標頭帶 turn id。之後斷線可從
        // GET /api/ask/{id}/stream?after=<lastSeq> 接回，不必重跑生成。
        // 舊版伺服器沒有這個標頭，行為與以前完全相同。
        const headerTurnId = res.headers.get('x-turn-id');
        if (headerTurnId) {
          turnId = headerTurnId;
          if (stopRequested) {
            // 標頭到達前就按了停止：現在有 id 了，立刻取消伺服器回合並中止，
            // 不讓生成在伺服器上無人接手地跑完。
            clearStopAbortTimer();
            cancelServerTurn(headerTurnId);
            controller.abort();
            throw new DOMException('Aborted', 'AbortError');
          }
          activeTurnId = headerTurnId;
          // 新回合一律接手續接紀錄：伺服器已回覆標頭。若請求其實會被 busy
          // 拒絕（舊回合仍在跑），終端錯誤時再還原舊紀錄。舊紀錄可能只剩
          // 在 sessionStorage（掛載後尚未續接），不能只看記憶體。
          const previousPersisted = persistedTurn ?? readPersistedTurn();
          if (previousPersisted && previousPersisted.turnId !== headerTurnId) {
            displacedPersisted = { ...previousPersisted };
          }
          persistedTurn = {
            turnId: headerTurnId,
            lastSeq: 0,
            prompt: text,
            conversationId: sentConversationId || '',
            startedAt,
            updatedAt: Date.now(),
            images: outgoingImages.length ? true : undefined,
            // 新對話回合：記下送出前已知的清單，重新載入後才能從歷史清單
            // 認出這個回合建立的那一筆（只當提示用，仍會核對建立時間）。
            knownConvIds: !sentConversationId ? [...knownConvIds] : undefined
          };
          persistSavedAt = 0;
          savePersistedTurn(persistedTurn);
        }

        const contentType = res.headers.get('content-type') || '';
        if (contentType.includes('text/event-stream') && res.body) {
          const completed = await readSSE(
            res.body,
            answer,
            () => {
              lastActivity = Date.now();
              warned = false;
            },
            streamState
          );
          if (completed) {
            if (answer.errorCode === 'busy' && displacedPersisted) {
              // 請求被 busy 拒絕：舊回合可能還在伺服器上跑，恢復它的紀錄。
              persistedTurn = displacedPersisted;
              displacedPersisted = null;
              savePersistedTurn(persistedTurn);
            }
            // 成功（done）一定清；錯誤事件只清自己回合的紀錄。
            if (
              !answer.error ||
              (persistedTurn && turnId && persistedTurn.turnId === turnId)
            ) {
              clearPersistedTurn();
            }
          }
          if (!completed && !answer.error) {
            networkFailure = '連線中斷，沒有收到完整回覆，請重試。';
          }
        } else {
          const data = await res.json().catch(() => ({}));
          if (!res.ok || data.code) {
            answer.errorCode = typeof data.code === 'string' ? data.code : '';
            answer.error = describeError(
              data.code || '',
              data.message || `HTTP ${res.status}`,
              data.retry_after
            );
            if (data.code === 'login_required' && meta) meta.login_required = true;
          } else {
            applyDone(answer, data as AskDone);
          }
        }
      } catch (err) {
        if ((err as Error).name === 'AbortError') {
          if (watchdogReason) {
            networkFailure = watchdogReason;
          } else {
            answer.stopped = true;
            if (!answer.text.trim()) answer.text = '（已停止產生）';
            pushProgress(answer, '已停止產生');
          }
        } else {
          networkFailure = '網路連線異常，請確認網路狀態後重試。';
        }
      }
      if (networkFailure) {
        // 伺服器上的回合不受斷線影響：先從最後事件序號接回原串流；
        // 接不到（回合過期／舊版伺服器）才退回「向歷史確認是否已完成」。
        clearInterval(watchdog); // 別讓 watchdog 覆寫 recovery 狀態或重複 abort
        // watchdog 中止的是 /api/ask 的 controller；recovery 若沿用會一進場
        // 就是 aborted。改用新 controller，停止鈕仍能取消它。
        const recoveryController = new AbortController();
        activeController = recoveryController;
        abortController = recoveryController;
        let settled = false;
        let outcome: 'settled' | 'gone' | 'failed' | null = null;
        if (turnId) {
          answer.status = '連線中斷，正在重新接上伺服器串流…';
          pushProgress(answer, '重新接上伺服器串流…');
          outcome = await resumeTurnStream(answer, {
            turnId,
            epoch,
            signal: recoveryController.signal,
            state: streamState
          });
          settled = outcome === 'settled';
        }
        if (!settled && !stopRequested && turnEpoch === epoch) {
          if (!turnId || outcome === 'gone') {
            // 回合確定不在伺服器上（舊版伺服器，或 404／410）：不會再有新
            // 內容，歷史中本回合最後一則回覆就是最終結果。turnId 為 null
            // 時（舊版伺服器）無法確認回合是否還在跑，要求內容必須是新的。
            answer.status = '連線中斷，正在向伺服器確認是否已完成回覆…';
            pushProgress(answer, '連線中斷，確認回覆是否完成…');
            const recovered = await recoverCompletedAnswer(answer, {
              prompt: text,
              priorText: turnId ? undefined : priorLastAssistant,
              knownConvIds,
              sinceMs: startedAt,
              epoch,
              signal: recoveryController.signal
            });
            if (recovered) {
              settled = true;
              pushProgress(answer, '已取回伺服器回覆');
            }
          } else {
            // 'failed'：回合可能還在伺服器上跑。歷史中的工具回合旁白不能
            // 當成最終回覆，也不提供會撞上 busy 的重送；保留續接紀錄，
            // 重新整理頁面即可再試著接回。
            networkFailure = '連線中斷，回覆仍在伺服器產生中；稍後重新整理頁面即可接回。';
            answer.prompt = undefined;
            answer.retryImages = undefined;
          }
        }
        if (settled) {
          if (!answer.error) {
            answer.recovered = true;
            answer.retryImages = undefined;
          }
          if (answer.errorCode === 'busy' && displacedPersisted) {
            // busy 終端事件經 recovery 重播回來：舊回合可能還在伺服器上跑，
            // 恢復它的紀錄（與直連 SSE 的處理一致）。
            persistedTurn = displacedPersisted;
            displacedPersisted = null;
            savePersistedTurn(persistedTurn);
          }
          if (!persistedTurn || !turnId || persistedTurn.turnId === turnId) clearPersistedTurn();
        } else if (stopRequested) {
          // 使用者在 recovery 期間按了停止：不要改跳錯誤卡。
          answer.stopped = true;
          if (!answer.text.trim()) answer.text = '（已停止產生）';
          pushProgress(answer, '已停止產生');
        } else {
          answer.error = networkFailure;
        }
      }
    } finally {
      clearInterval(watchdog);
      // 只清自己回合的停止計時器：舊回合收尾不能讓新回合的停止失效。
      if (stopAbortTimerEpoch === epoch) clearStopAbortTimer();
      // 舊回合的 finally 不能清掉新回合剛啟動的計時器。
      if (clockEpoch === clockToken) {
        clearInterval(clockTimer);
        clockTimer = undefined;
      }
      answer.status = undefined;
      // 只有還擁有共享串流狀態時才重設：recovery 期間使用者可能已切換
      // 對話或開始新回合，舊回合不能把新回合的 sending／停止鈕清掉。
      if (abortController === activeController) abortController = null;
      // 以 id 對位清除（而不是只看 epoch）：導覽失敗等情況下 epoch 可能已
      // 被遞增，但這個回合仍是 activeTurnId 的持有者。
      if (turnId && activeTurnId === turnId) activeTurnId = null;
      if (streamingMessageId === answer.id) {
        streamingMessageId = null;
        sending = false;
      }
      if (turnEpoch === epoch && !conversationId && wasNewConv) {
        // Keep the new-conversation flag intact until the server actually issues a conversation id.
        pendingNewConversation = true;
      }
      scrollToBottom('instant', true);
    }
  }

  // recoverCompletedAnswer 在串流中斷後向伺服器確認該回合是否已完成：
  // 以「最後一則符合本次提問的 user 訊息」對位，只採用它之後的助理訊息——
  // 回合之前的舊回覆不可能是這次的答案。伺服器每個工具回合的中間旁白也會
  // 各自寫入歷史，取最後一則非空 assistant 即目前為止的最終內容。
  // 新對話（done 前 conversationId 仍為空）會先從對話清單認出這次建立的
  // 那一筆。伺服器可能晚幾秒才寫入歷史，因此分次重試而不是只查一次。
  async function recoverCompletedAnswer(
    answer: ChatMessage,
    opts: {
      prompt: string;
      // 舊版伺服器（沒有 turn id）無法確認回合是否還在跑：要求回覆必須
      // 與中斷前的上一則助理訊息不同，避免把舊答案當成這次的結果。
      priorText?: string;
      knownConvIds: Set<string>;
      // 回合開始時間（用戶端毫秒）：用來認出回合期間新建的對話。
      sinceMs: number;
      epoch: number;
      signal: AbortSignal;
      // 重新載入後續接（快照不完整）才允許以建立時間認出新對話；
      // 進行中的請求快照是完整的，用時間備援會誤認剛建立的舊對話。
      allowRecentDiscovery?: boolean;
    }
  ): Promise<boolean> {
    let convId = conversationId;
    let discovered = false;
    const promptText = opts.prompt.trim();
    const delays = [1200, 2500, 4000];
    for (const delay of delays) {
      // 給伺服器一點時間把剛完成的回合寫入歷史。
      await new Promise((resolve) => setTimeout(resolve, delay));
      if (turnEpoch !== opts.epoch) return false;
      const signal = withTimeoutSignal(opts.signal, 10_000);
      try {
        if (!convId) {
          const foundConv = await discoverNewConversation(
            opts.knownConvIds,
            opts.sinceMs,
            opts.allowRecentDiscovery === true,
            signal
          );
          if (!foundConv) continue;
          convId = foundConv;
          discovered = true;
          if (turnEpoch !== opts.epoch) return false;
        }
        const res = await fetch(`/api/conversations/${encodeURIComponent(convId)}`, {
          headers: { Accept: 'application/json' },
          signal
        });
        if (!res.ok) continue;
        const skew = serverClockSkew(res);
        const data = await res.json();
        if (turnEpoch !== opts.epoch) return false;
        if (!discovered && conversationId !== convId) return false;
        const list: ConversationDetailMessage[] = Array.isArray(data?.messages) ? data.messages : [];
        // 找最後一則符合本次提問、且建立時間不早於回合開始的 user 訊息：
        // 本回合的訊息一定在 startedAt 前後才建立；比對失敗代表那是上一次
        // 相同的提問（本回合的訊息可能已被 busy／timeout 的清理刪掉）。
        const cutoff = opts.sinceMs + skew - recoveryClockSkewMs;
        let lastUser = -1;
        for (let i = list.length - 1; i >= 0; i--) {
          const item = list[i];
          if (!item || item.role !== 'user') continue;
          const text = normalizePromptText(typeof item.content === 'string' ? item.content : '');
          if (promptText && text !== normalizePromptText(promptText)) continue;
          const ts = Date.parse(item.created_at || '');
          if (Number.isFinite(ts) && ts < cutoff) continue;
          lastUser = i;
          break;
        }
        if (lastUser < 0) continue;
        // 純圖片提問沒有文字可對位：只有在新對話情境才採用。
        if (!promptText && !discovered) return false;
        // 只採用它與下一則 user 之間最後一則非空 assistant：跨越到後續
        // 提問之後的訊息屬於別的回合，不能當成這次的回覆。
        let lastAssistant = -1;
        for (let i = lastUser + 1; i < list.length; i++) {
          const item = list[i];
          if (!item) continue;
          if (item.role === 'user') break;
          if (item.role !== 'assistant') continue;
          const text = typeof item.content === 'string' ? item.content.trim() : '';
          if (text) lastAssistant = i;
        }
        if (lastAssistant < 0) continue;
        const content = (list[lastAssistant].content || '').trim();
        if (!content) continue;
        if (opts.priorText && content === opts.priorText) continue;
        if (turnEpoch !== opts.epoch) return false;
        answer.text = content;
        if (discovered) {
          rememberConversation(convId);
          pendingNewConversation = false;
          conversationArchived = false;
        }
        void loadConversations({ silent: true });
        return true;
      } catch {
        // 使用者按停止：不必再試。其餘（離線／逾時）留給下一輪。
        if (opts.signal.aborted) return false;
      }
    }
    return false;
  }

  async function discoverNewConversation(
    knownIds: Set<string>,
    sinceMs: number,
    allowRecentFallback: boolean,
    signal: AbortSignal
  ): Promise<string | null> {
    try {
      const res = await fetch('/api/conversations', {
        headers: { Accept: 'application/json' },
        signal
      });
      if (!res.ok) return null;
      const skew = serverClockSkew(res);
      const data = await res.json();
      const list: ConversationSummary[] = Array.isArray(data?.conversations) ? data.conversations : [];
      // 送出前提問時的快照差集：唯一新增的一筆就是這個回合建立的對話。
      const fresh = list.filter(
        (item) => typeof item?.id === 'string' && item.id && !knownIds.has(item.id)
      );
      if (fresh.length === 1) return fresh[0].id;
      if (!allowRecentFallback) return null;
      // 重新載入後快照已包含該對話（差集為空）：改以建立時間認出回合期間
      // 新建的唯一一筆。只限掛載續接（快照本來就不完整）；進行中的請求
      // 若用時間備援，會把回合前剛建立的舊對話誤認成這次新建的。
      const cutoff = sinceMs + skew - recoveryClockSkewMs;
      const created = list.filter((item) => {
        if (typeof item?.id !== 'string' || !item.id) return false;
        const ts = Date.parse(item.created_at || '');
        return Number.isFinite(ts) && ts >= cutoff;
      });
      return created.length === 1 ? created[0].id : null;
    } catch {
      return null;
    }
  }

  function withTimeoutSignal(signal: AbortSignal, ms: number): AbortSignal {
    if (typeof AbortSignal === 'undefined') return signal;
    const timeout = typeof AbortSignal.timeout === 'function' ? AbortSignal.timeout(ms) : null;
    if (!timeout) return signal;
    const anyFn = (AbortSignal as unknown as { any?: (signals: AbortSignal[]) => AbortSignal }).any;
    if (typeof anyFn === 'function') return anyFn([signal, timeout]);
    // 舊引擎沒有 AbortSignal.any：至少讓停止鈕能取消，不掛 10 秒上限。
    return signal;
  }

  // resumeTurnStream 重新接上伺服器持有的回合串流：以已收到的最後事件
  // 序號續傳，伺服器重放缺漏事件（必要時先送 snapshot 還原全文）。
  // 'settled'＝已收到 done／error 終端事件；'gone'＝回合已過期（404/410）；
  // 'failed'＝重試耗盡或連線持續失敗，交由呼叫端決定下一步。
  async function resumeTurnStream(
    answer: ChatMessage,
    opts: { turnId: string; epoch: number; signal: AbortSignal; state: StreamState }
  ): Promise<'settled' | 'gone' | 'failed'> {
    for (const delay of resumeDelays) {
      if (turnEpoch !== opts.epoch || stopRequested) return 'failed';
      if (!(await sleepUnlessAborted(delay, opts.signal))) return 'failed';
      if (turnEpoch !== opts.epoch || stopRequested || opts.signal.aborted) return 'failed';
      const attempt = new AbortController();
      const onAbort = () => attempt.abort();
      opts.signal.addEventListener('abort', onAbort, { once: true });
      // 伺服器每 15 秒送 keepalive；太久沒有任何位元組就換下一次嘗試。
      let lastActivity = Date.now();
      const idle = setInterval(() => {
        if (Date.now() - lastActivity > resumeIdleMs) attempt.abort();
      }, 1000);
      try {
        const res = await fetch(
          `/api/ask/${encodeURIComponent(opts.turnId)}/stream?after=${opts.state.lastSeq}`,
          {
            headers: { Accept: 'text/event-stream' },
            signal: attempt.signal
          }
        );
        lastActivity = Date.now();
        if (res.status === 404 || res.status === 410) return 'gone';
        const contentType = res.headers.get('content-type') || '';
        if (!res.ok || !res.body || !contentType.includes('text/event-stream')) {
          continue; // 5xx／代理錯誤：等下一輪重試
        }
        answer.status = '已重新接上伺服器串流…';
        pushProgress(answer, '已重新接上伺服器串流');
        const completed = await readSSE(
          res.body,
          answer,
          () => {
            lastActivity = Date.now();
          },
          opts.state
        );
        if (completed) return 'settled';
        // 串流又斷：帶著最新序號再試一次。
      } catch {
        // 使用者停止或切換對話：不要再試。
        if (opts.signal.aborted) return 'failed';
        // 其餘（斷網、逾時）：等下一輪重試。
      } finally {
        clearInterval(idle);
        opts.signal.removeEventListener('abort', onAbort);
      }
    }
    return 'failed';
  }

  function sleepUnlessAborted(ms: number, signal: AbortSignal): Promise<boolean> {
    return new Promise((resolve) => {
      if (signal.aborted) {
        resolve(false);
        return;
      }
      const onAbort = () => {
        clearTimeout(timer);
        resolve(false);
      };
      const timer = setTimeout(() => {
        signal.removeEventListener('abort', onAbort);
        resolve(true);
      }, ms);
      signal.addEventListener('abort', onAbort, { once: true });
    });
  }

  // resumePersistedTurn 在頁面重新載入後接回進行中的回合：回合在伺服器上
  // 仍有事件日誌（完成後保留 10 分鐘），重新載入不會丟掉正在產生的回覆。
  async function resumePersistedTurn(entry: PersistedTurn) {
    if (sending) return;
    if (Date.now() - entry.updatedAt > persistedTurnMaxAgeMs) {
      clearPersistedTurn();
      return;
    }
    if (conversationId && conversationId !== entry.conversationId) {
      // 已選取別的對話：不要把回合接錯地方。entry.conversationId 為空表示
      // 這是「新對話」的回合，只允許在頁面仍為新對話狀態時續接。紀錄先
      // 保留（回到該對話或送出遇 busy 時還能接回），過期後自然失效。
      return;
    }
    const promptText = entry.prompt.trim();
    // 歷史已載入時先對位（剝掉伺服器附加的圖片標記），避免使用者訊息重複。
    let lastUserIdx = -1;
    for (let i = messages.length - 1; i >= 0; i--) {
      if (messages[i].role === 'user') {
        lastUserIdx = i;
        break;
      }
    }
    const promptInHistory =
      lastUserIdx >= 0 &&
      normalizePromptText(messages[lastUserIdx].text || '') === normalizePromptText(promptText);
    // 回合進行中伺服器也會把工具回合的中間旁白寫進歷史，所以「歷史已有
    // assistant 訊息」不能當成回合已完成的證據；一律續接，讓終端事件決定
    // 結果。若 done 的完整回覆與歷史最後一則回覆相同，再把佔位訊息移除。
    let priorAssistantText = '';
    for (let i = messages.length - 1; i >= 0; i--) {
      const m = messages[i];
      if (m.role === 'assistant' && m.text.trim()) {
        priorAssistantText = m.text.trim();
        break;
      }
    }

    const epoch = ++turnEpoch;
    sending = true;
    stopRequested = false;
    if (promptText && !promptInHistory) {
      pushMessage({ id: nextId++, role: 'user', text: promptText });
    }
    const answer = pushMessage({
      id: nextId++,
      role: 'assistant',
      text: '',
      status: '正在重新接上伺服器串流…',
      // 圖片沒有持久化：帶圖提問若續接失敗，不提供會靜默丟圖的「重新送出」。
      prompt: promptText && !entry.images ? promptText : undefined
    });
    answer.startedAt = entry.startedAt;
    answer.progress = [{ text: '重新接上伺服器串流…', at: Date.now() }];
    nowTick = Date.now();
    const clockToken = ++clockEpoch;
    clearInterval(clockTimer);
    clockTimer = setInterval(() => {
      if (clockEpoch === clockToken) nowTick = Date.now();
    }, 1000);
    streamingMessageId = answer.id;
    activeTurnId = entry.turnId;
    persistedTurn = { ...entry, lastSeq: 0 };
    persistSavedAt = 0;
    savePersistedTurn(persistedTurn);
    const controller = new AbortController();
    abortController = controller;
    // 重新載入後本地緩衝是空的：一律從 after=0 重放整份事件日誌（日誌曾
    // 摺疊時伺服器會先送 snapshot 還原文字）。注意摺疊前的 status／image
    // 事件不在重播日誌裡，只有摺疊後送出的圖卡才會重現。
    const state: StreamState = { lastSeq: 0, onSeq: (seq) => trackTurnSeq(seq, entry.turnId) };
    scrollToBottom('instant', true);
    try {
      const outcome = await resumeTurnStream(answer, {
        turnId: entry.turnId,
        epoch,
        signal: controller.signal,
        state
      });
      let settled = outcome === 'settled';
      if (
        !settled &&
        outcome === 'gone' &&
        !stopRequested &&
        !controller.signal.aborted &&
        turnEpoch === epoch
      ) {
        // 回合已過期：確認是否其實已完成並寫入歷史。
        answer.status = '正在向伺服器確認是否已完成回覆…';
        pushProgress(answer, '確認回覆是否完成…');
        const knownConvIds = new Set(
          [...conversations, ...archivedConversations].map((item) => item.id)
        );
        settled = await recoverCompletedAnswer(answer, {
          prompt: promptText,
          knownConvIds,
          sinceMs: entry.startedAt,
          epoch,
          signal: controller.signal,
          allowRecentDiscovery: true
        });
        if (settled) pushProgress(answer, '已取回伺服器回覆');
      }
      if (settled) {
        if (!answer.error) {
          if (priorAssistantText && answer.text.trim() === priorAssistantText) {
            if (answer.cards?.length) {
              // 歷史不保存圖卡：保留重播得到的圖卡，只清掉與歷史重複的文字。
              answer.text = '';
            } else {
              // 回合其實在關頁前就完成了、歷史已有同一則回覆：移除佔位訊息。
              messages = messages.filter((m) => m.id !== answer.id);
            }
          } else {
            answer.recovered = true;
            answer.retryImages = undefined;
          }
        }
        clearPersistedTurn();
      } else if (stopRequested) {
        answer.stopped = true;
        if (!answer.text.trim()) answer.text = '（已停止產生）';
        pushProgress(answer, '已停止產生');
      } else if (!controller.signal.aborted && turnEpoch === epoch) {
        if (outcome === 'gone') {
          // 回合確定不在了：可安全重試。
          answer.error = '先前的回覆已無法接回，請重試。';
          clearPersistedTurn();
        } else {
          // 回合可能仍在伺服器上跑：不提供會撞上 busy／造成重複提問的重試，
          // 保留續接紀錄，重新整理頁面即可再試著接回。
          answer.error =
            '無法重新接上先前的回覆；回合可能仍在伺服器產生中，稍後重新整理頁面即可接回。';
          answer.prompt = undefined;
          answer.retryImages = undefined;
        }
      }
    } finally {
      if (clockEpoch === clockToken) {
        clearInterval(clockTimer);
        clockTimer = undefined;
      }
      answer.status = undefined;
      if (abortController === controller) abortController = null;
      if (streamingMessageId === answer.id) {
        streamingMessageId = null;
        sending = false;
      }
      if (turnEpoch === epoch) activeTurnId = null;
      scrollToBottom('instant', true);
    }
  }

  async function readSSE(
    stream: ReadableStream<Uint8Array>,
    answer: ChatMessage,
    onActivity?: () => void,
    state?: StreamState
  ): Promise<boolean> {
    const reader = stream.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    let completed = false;

    try {
      while (true) {
        const { value, done } = await reader.read();
        if (done) break;
        onActivity?.();
        buffer += decoder.decode(value, { stream: true });

        let sep: number;
        while ((sep = buffer.indexOf('\n\n')) !== -1) {
          const frame = buffer.slice(0, sep);
          buffer = buffer.slice(sep + 2);
          if (handleFrame(frame, answer, state)) completed = true;
        }
      }
      if (buffer.trim() && handleFrame(buffer, answer, state)) {
        completed = true;
      }
    } catch (err) {
      // 終端事件（done／error）已處理完、連線才斷：視為完成，
      // 避免對已完成的回合重試並誤報失敗。其餘（watchdog／使用者中止）照舊拋出。
      if (!completed) throw err;
    }
    return completed;
  }

  function handleFrame(frame: string, answer: ChatMessage, state?: StreamState): boolean {
    let event = 'message';
    let frameSeq = 0;
    const dataLines: string[] = [];
    for (const rawLine of frame.split('\n')) {
      const line = rawLine.replace(/\r$/, '');
      if (line.startsWith(':')) continue;
      if (line.startsWith('event:')) event = line.slice(6).trim();
      else if (line.startsWith('data:')) dataLines.push(line.slice(5).trimStart());
      else if (line.startsWith('id:')) {
        // 伺服器持有回合的事件序號：斷線後作為續傳的 after。
        const seq = Number(line.slice(3).trim());
        if (Number.isFinite(seq) && seq > 0) frameSeq = seq;
      }
    }
    if (dataLines.length === 0) return false;
    try {
      const payload = JSON.parse(dataLines.join('\n'));
      // 只有整幀解析成功才提交序號：連線若斷在一幀中途（JSON 截斷），
      // 續傳必須從這一幀重放，否則會少一段內容。
      if (state && frameSeq > state.lastSeq) {
        state.lastSeq = frameSeq;
        state.onSeq?.(frameSeq);
      }
      return handleEvent(event, payload, answer);
    } catch {
      return false;
    }
  }

  function handleEvent(
    event: string,
    data: Record<string, unknown>,
    answer: ChatMessage
  ): boolean {
    if (event === 'snapshot' && typeof data.t === 'string') {
      // 續傳時伺服器把摺疊後的完整回覆一次送來：取代目前緩衝，不能追加。
      answer.text = data.t;
      answer.status = undefined;
      pushProgress(answer, '重新接上串流，已還原進度');
      scrollToBottom();
      return false;
    }
    if (event === 'delta' && typeof data.t === 'string') {
      if (!answer.text.trim()) pushProgress(answer, '開始產生回覆');
      answer.status = undefined;
      answer.text += data.t;
      scrollToBottom();
      return false;
    }
    if (event === 'status' && typeof data.t === 'string') {
      answer.status = data.t;
      pushProgress(answer, data.t);
      scrollToBottom();
      return false;
    }
    if (event === 'image' && typeof data.data === 'string' && data.data.length > 0) {
      const mime = typeof data.mime === 'string' && data.mime ? data.mime : 'image/png';
      const name = typeof data.name === 'string' && data.name ? data.name : 'card.png';
      const card: GeneratedCard = { mime, name, src: `data:${mime};base64,${data.data}` };
      answer.cards = answer.cards ? [...answer.cards, card] : [card];
      scrollToBottom();
      return false;
    }
    if (event === 'done') {
      // done 是終端事件：收到即完成，之後不會再有可續傳的內容；
      // 續傳用的 turn id 只能來自 /api/ask 的回應標頭。
      applyDone(answer, {
        reply: typeof data.reply === 'string' ? data.reply : answer.text,
        conversation_id: typeof data.conversation_id === 'string' ? data.conversation_id : '',
        requests_left_today:
          typeof data.requests_left_today === 'number' ? data.requests_left_today : requestsLeft,
        logged_in: Boolean(data.logged_in)
      });
      return true;
    }
    if (event === 'error') {
      pushProgress(answer, '伺服器回報錯誤');
      answer.errorCode = typeof data.code === 'string' ? data.code : '';
      answer.error = describeError(
        typeof data.code === 'string' ? data.code : '',
        typeof data.message === 'string' ? data.message : '',
        typeof data.retry_after === 'number' ? data.retry_after : undefined
      );
      if (data.code === 'login_required' && meta) meta.login_required = true;
      return true;
    }
    return false;
  }

  function applyDone(answer: ChatMessage, done: AskDone) {
    answer.status = undefined;
    pushProgress(answer, '回覆完成');
    const prev = answer.text.trim();
    const nextReply = (done.reply || '').trim();
    if (prev && nextReply && prev !== nextReply) {
      // Preserve intermediate streaming trace if the server replaced it with a curated summary.
      const prefix = prev.slice(0, Math.min(48, prev.length));
      if (!nextReply.startsWith(prefix)) {
        answer.streamTrace = prev;
      }
    }
    if (done.reply) answer.text = done.reply;
    // 合併歷史時留下的重複候選：done 後文字相同且緊鄰在回答前才移除
    // （若串流結果與歷史不同，該歷史訊息是別的內容，保留）。
    if (answer.historyDuplicateId != null) {
      const answerIdx = messages.findIndex((m) => m.id === answer.id);
      const prev = answerIdx > 0 ? messages[answerIdx - 1] : undefined;
      if (prev && prev.id === answer.historyDuplicateId) {
        const prevText = (prev.text || '').trim();
        const nextText = (answer.text || '').trim();
        if (prevText && prevText === nextText) messages.splice(answerIdx - 1, 1);
      }
      answer.historyDuplicateId = undefined;
    }
    // 成功後不會再顯示重試鈕：釋放整組圖片的 base64，長對話才不會囤積記憶體。
    answer.retryImages = undefined;
    if (done.conversation_id) {
      rememberConversation(done.conversation_id);
      // 回合已完成：之後的訊息延續這個對話，不該再以「新對話」送出
      // （例如掛載時點到已刪除的對話把頁面重置成新對話後又續接成功）。
      pendingNewConversation = false;
    }
    if (done.requests_left_today !== null) requestsLeft = done.requests_left_today;
    if (meta && done.logged_in !== meta.logged_in) meta.logged_in = done.logged_in;
    const wasArchived = conversationArchived;
    conversationArchived = false;
    scrollToBottom();
    void loadConversations({ silent: true });
    if (wasArchived || archivedHistoryState === 'ready' || historyTab === 'archived') {
      void loadArchivedConversations({ silent: true });
    }
  }

  function stopStreaming() {
    stopRequested = true;
    const turnId = activeTurnId;
    if (turnId) {
      // 伺服器持有的回合不會因斷線停止：明確 cancel，停止鈕才真的停止生成。
      cancelServerTurn(turnId);
      activeTurnId = null;
      if (persistedTurn?.turnId === turnId) clearPersistedTurn();
      abortController?.abort();
      return;
    }
    if (sending) {
      // /api/ask 的回應標頭還沒到，還不知道 turn id：先等一小段時間讓
      // 標頭回來、立刻 cancel 伺服器回合；逾時才直接中止連線（此時無從
      // 得知 id，回合只能自行走到終點）。計時器只中止按下停止時的那個
      // controller，不能波及之後才開始的回合。
      const controller = abortController;
      const epoch = turnEpoch;
      clearStopAbortTimer();
      stopAbortTimerEpoch = epoch;
      stopAbortTimer = setTimeout(() => {
        stopAbortTimer = undefined;
        stopAbortTimerEpoch = -1;
        if (turnEpoch === epoch) controller?.abort();
      }, 800);
      return;
    }
    abortController?.abort();
  }

  function toggleHistory() {
    historyOpen = !historyOpen;
    if (!historyOpen) return;
    if (historyTab === 'archived') {
      if (archivedHistoryState === 'idle' || archivedHistoryState === 'error') {
        void loadArchivedConversations();
      }
    } else if (historyState === 'idle' || historyState === 'error') {
      void loadConversations();
    }
  }

  function closeHistory() {
    historyOpen = false;
    document.getElementById('history-toggle-btn')?.focus();
  }

  function switchHistoryTab(nextTab: 'active' | 'archived') {
    historyTab = nextTab;
    historyActionError = '';
    if (nextTab === 'archived') {
      if (archivedHistoryState === 'idle' || archivedHistoryState === 'error') {
        void loadArchivedConversations();
      }
    } else if (historyState === 'idle' || historyState === 'error') {
      void loadConversations();
    }
  }

  async function loadConversations(opts?: { silent?: boolean }) {
    const silent = Boolean(opts?.silent);
    if (!silent) {
      historyState = 'loading';
      historyError = '';
    }
    try {
      const res = await fetch('/api/conversations', {
        headers: { Accept: 'application/json' }
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      conversations = normalizeConversations(data);
      historyState = 'ready';
      historyError = '';
    } catch {
      if (!silent || historyState !== 'ready') {
        historyState = 'error';
        historyError = '無法載入歷史對話清單，請稍後重試。';
      }
    }
  }

  async function loadArchivedConversations(opts?: { silent?: boolean }) {
    const silent = Boolean(opts?.silent);
    if (!silent) {
      archivedHistoryState = 'loading';
      archivedHistoryError = '';
    }
    try {
      const res = await fetch('/api/conversations?archived=true', {
        headers: { Accept: 'application/json' }
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      archivedConversations = normalizeConversations(data);
      archivedHistoryState = 'ready';
      archivedHistoryError = '';
    } catch {
      if (!silent || archivedHistoryState !== 'ready') {
        archivedHistoryState = 'error';
        archivedHistoryError = '無法載入已封存對話清單，請稍後重試。';
      }
    }
  }

  // firstUserMessageText 回傳詳情中第一則 user 訊息（正規化後）；純圖片
  // 提問是空字串，沒有 user 訊息則是 null。
  function firstUserMessageText(data: unknown): string | null {
    const list = (data as { messages?: unknown } | null)?.messages;
    if (!Array.isArray(list)) return null;
    for (const item of list) {
      const msg = item as ConversationDetailMessage;
      if (!msg || msg.role !== 'user') continue;
      return normalizePromptText(typeof msg.content === 'string' ? msg.content : '');
    }
    return null;
  }

  // matchesNewConversationTurn 判斷載入到的對話是不是「這個新對話回合」
  // 建立的那一筆：不在送出前的清單快照裡、建立時間吻合、第一則提問相符。
  // 純圖片提問的提問文字是空字串，第一則 user 訊息正規化後也是空字串。
  function matchesNewConversationTurn(
    record: PersistedTurn,
    id: string,
    data: unknown,
    res: Response
  ): boolean {
    const detail = data as { created_at?: unknown } | null;
    const createdTs = Date.parse(typeof detail?.created_at === 'string' ? detail.created_at : '');
    if (!Number.isFinite(createdTs)) return false;
    if (createdTs < record.startedAt + serverClockSkew(res) - recoveryClockSkewMs) return false;
    if (firstUserMessageText(data) !== normalizePromptText(record.prompt)) return false;
    return !(Array.isArray(record.knownConvIds) && record.knownConvIds.includes(id));
  }

  // mergeHistoryKeepingTurn 套用伺服器歷史，同時保留正在串流的回答：
  // 歷史尚不含最終回覆，直接覆蓋會讓 done 更新到已不在畫面上的物件。
  // 使用者訊息若已在歷史中就不重複插入（含圖提問以正規化文字比對）；
  // 歷史若已含同一段助理旁白／最終回覆，只保留串流中的那一則。
  // 找不到串流中的回答時回傳 false，交由呼叫端照一般切換處理。
  function mergeHistoryKeepingTurn(id: string, data: unknown): boolean {
    const detail = data as { messages?: unknown; archived_at?: unknown } | null;
    const liveAnswer =
      streamingMessageId != null ? messages.find((m) => m.id === streamingMessageId) : undefined;
    if (!liveAnswer) return false;
    const idx = messages.findIndex((m) => m.id === liveAnswer.id);
    const prev = idx > 0 ? messages[idx - 1] : undefined;
    let tail: ChatMessage[] = prev && prev.role === 'user' ? [prev, liveAnswer] : [liveAnswer];
    const mapped = mapConversationMessages(detail?.messages, nextId);
    // 本地若有歷史沒有的訊息（例如失敗回合的提問與重試卡），不要用伺服器
    // 快照覆蓋掉；這種情況本地本來就已有歷史，保留現況即可。
    const keyOf = (m: ChatMessage) =>
      `${m.role}\u0000${
        m.role === 'user' ? normalizePromptText(m.text || '') : (m.text || '').trim()
      }`;
    const historyKeys = new Set(mapped.messages.map(keyOf));
    const tailIds = new Set(tail.map((m) => m.id));
    const hasLocalOnly = messages.some((m) => !tailIds.has(m.id) && !historyKeys.has(keyOf(m)));
    if (hasLocalOnly) {
      rememberConversation(id);
      pendingNewConversation = false;
      return true;
    }
    nextId = mapped.nextId;
    if (tail.length === 2) {
      let lastUserText: string | null = null;
      for (let i = mapped.messages.length - 1; i >= 0; i--) {
        if (mapped.messages[i].role === 'user') {
          lastUserText = normalizePromptText(mapped.messages[i].text || '');
          break;
        }
      }
      if (lastUserText !== null && lastUserText === normalizePromptText(tail[0].text || '')) {
        tail = tail.slice(1);
      }
    }
    // 歷史最後一則若是助理訊息，且與串流內容相同（互為前綴），只留串流版。
    const liveText = liveAnswer.text.trim();
    if (liveText && mapped.messages.length) {
      const last = mapped.messages[mapped.messages.length - 1];
      if (last.role === 'assistant') {
        const histText = (last.text || '').trim();
        if (histText && (liveText.startsWith(histText) || histText.startsWith(liveText))) {
          mapped.messages.pop();
        }
      }
    } else if (!liveText && mapped.messages.length) {
      // 串流還沒吐字（續接等待中）：歷史中的最終回覆稍後可能與 done 的
      // 回覆相同；先記下候選，done 時若文字相同且緊鄰在回答前才移除。
      const last = mapped.messages[mapped.messages.length - 1];
      liveAnswer.historyDuplicateId = last.role === 'assistant' ? last.id : undefined;
    }
    messages = [...mapped.messages, ...tail];
    conversationArchived =
      typeof detail?.archived_at === 'string' && detail.archived_at.length > 0;
    rememberConversation(id);
    pendingNewConversation = false;
    scrollToBottom('instant', true);
    return true;
  }

  async function fetchConversationDetail(id: string, opts?: { silentNotFound?: boolean; force?: boolean }) {
    if (!id) return;
    // 先中止上一個還沒回來的 detail 請求：即使這次點的是目前對話（要保留
    // 回合），也不能讓先前點的另一個對話稍後把畫面切走。
    detailAbortController?.abort();
    // 點選目前正在串流的同一個對話（例如手機上想關抽屜）：不要取消回合。
    // force 用在錯誤橫幅的「重試」：即使回合正在串流也要重新載入歷史。
    if (!opts?.force && sending && id === conversationId) return;
    attachmentsEpoch++;
    const controller = new AbortController();
    detailAbortController = controller;

    // 回合的取消延後到切換確定成功：導覽失敗（斷網）時原回合仍在跑，
    // 不該已經先被取消、訊息也被刪掉。
    loadingConversationId = id;
    conversationLoadError = '';
    failedConversationId = '';
    if (!opts?.silentNotFound) historyNotice = '';
    attachmentError = '';
    attachments = [];

    try {
      const res = await fetch(`/api/conversations/${encodeURIComponent(id)}`, {
        headers: { Accept: 'application/json' },
        // 行動網路停滯時 fetch 可能永遠不 settle：逾時就當載入失敗，
        // 不要讓載入骨架與停用的輸入框無限卡住。
        signal: withTimeoutSignal(controller.signal, 15_000)
      });
      if (detailAbortController !== controller) return;
      if (res.status === 404) {
        abortActiveTurn();
        turnEpoch++;
        sending = false;
        streamingMessageId = null;
        // 對話已刪除：屬於它的續接紀錄也不可能再有意義（掛載時全域
        // persistedTurn 還是空的，要直接檢查 sessionStorage 裡的那筆）。
        const staleTurn = readPersistedTurn();
        if (staleTurn?.conversationId === id) clearPersistedTurn();
        conversations = conversations.filter((item) => item.id !== id);
        archivedConversations = archivedConversations.filter((item) => item.id !== id);
        messages = [];
        conversationArchived = false;
        rememberConversation('');
        if (!opts?.silentNotFound) {
          pendingNewConversation = true;
          historyNotice = '該歷史對話已不存在，已為你切換為新對話。';
          tab = 'chat';
        }
        return;
      }
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      if (detailAbortController !== controller) return;

      // 回合所屬的對話被重新開啟（例如載入期間使用者又點了同一筆）：
      // 保留串流中的訊息與進度，不要把回合取消；已抓到的歷史仍然套用。
      if (sending) {
        const activeRecord =
          activeTurnId && persistedTurn && persistedTurn.turnId === activeTurnId
            ? persistedTurn
            : null;
        if (id === conversationId || (activeRecord && activeRecord.conversationId === id)) {
          if (mergeHistoryKeepingTurn(id, data)) return;
        }
        if (activeRecord && !activeRecord.conversationId) {
          // 新對話回合進行中：conversationId 還是空的。用身分條件認出
          // 「這個回合建立的那一筆」（見 matchesNewConversationTurn）。
          // 認不出來就照一般切換處理，不憑時間猜。
          if (
            matchesNewConversationTurn(activeRecord, id, data, res) &&
            mergeHistoryKeepingTurn(id, data)
          ) {
            if (persistedTurn) {
              persistedTurn.conversationId = id;
              savePersistedTurn(persistedTurn);
            }
            return;
          }
        }
      }

      // 切換確定成功才放棄原回合：取消伺服器生成並讓串流收尾。
      abortActiveTurn();
      turnEpoch++;
      sending = false;
      streamingMessageId = null;
      const mapped = mapConversationMessages(data?.messages, nextId);
      messages = mapped.messages;
      nextId = mapped.nextId;
      conversationArchived = typeof data?.archived_at === 'string' && data.archived_at.length > 0;
      confirmingBannerDelete = false;
      rememberConversation(typeof data?.id === 'string' && data.id ? data.id : id);
      pendingNewConversation = false;
      // 續接紀錄還不知道這個新對話的 id（回合在 done 前中斷）：載入到的
      // 對話若符合身分條件就補回 id，之後重新整理才接得回。
      if (
        persistedTurn &&
        !persistedTurn.conversationId &&
        matchesNewConversationTurn(persistedTurn, id, data, res)
      ) {
        persistedTurn.conversationId = id;
        savePersistedTurn(persistedTurn);
      }
      tab = 'chat';
      scrollToBottom('instant', true);
    } catch (err) {
      // 自己中止（切換導覽、元件卸載）才靜默；逾時與網路錯誤要讓使用者看到。
      if (controller.signal.aborted) return;
      // silentNotFound 只用在掛載還原：404 已在上方處理，但網路錯誤／逾時
      // 不能把使用者上次的對話清掉，也要給重試入口——否則畫面空白，之後
      // 送出的訊息會接進看不見的歷史。
      conversationLoadError = '無法載入這筆歷史對話，請重試。';
      failedConversationId = id;
    } finally {
      if (detailAbortController === controller) {
        loadingConversationId = '';
        detailAbortController = null;
      }
    }
  }

  async function selectConversation(id: string) {
    if (!id) return;
    if (typeof window !== 'undefined' && window.matchMedia('(max-width: 1023px)').matches) {
      historyOpen = false;
    }
    await fetchConversationDetail(id);
  }

  function conversationLabel(id: string): string {
    const found =
      conversations.find((item) => item.id === id) ||
      archivedConversations.find((item) => item.id === id);
    return found?.title || '這筆對話';
  }

  async function archiveConversation(id: string, archived: boolean) {
    if (!id || mutatingConversationId) return;
    mutatingConversationId = id;
    historyActionError = '';
    const label = conversationLabel(id);
    try {
      const res = await fetch(`/api/conversations/${encodeURIComponent(id)}`, {
        method: 'PATCH',
        headers: {
          'Content-Type': 'application/json',
          Accept: 'application/json'
        },
        body: JSON.stringify({ archived })
      });
      if (res.status === 404) {
        conversations = conversations.filter((item) => item.id !== id);
        archivedConversations = archivedConversations.filter((item) => item.id !== id);
        if (conversationId === id) {
          startNewConversation();
        }
        historyNotice = '該歷史對話已不存在，清單已更新。';
        return;
      }
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        historyActionError = describeError(data.code || '', data.message || `HTTP ${res.status}`, data.retry_after);
        return;
      }
      if (archived) {
        conversations = conversations.filter((item) => item.id !== id);
        if (conversationId === id) {
          abandonTurn();
          turnEpoch++;
          attachmentsEpoch++;
          sending = false;
          streamingMessageId = null;
          messages = [];
          attachments = [];
          attachmentError = '';
          conversationArchived = false;
          confirmingBannerDelete = false;
          rememberConversation('');
          pendingNewConversation = true;
          historyNotice = `已封存對話「${label}」，可於歷史記錄的「已封存」分頁找回。`;
        }
        void loadArchivedConversations({ silent: true });
      } else {
        archivedConversations = archivedConversations.filter((item) => item.id !== id);
        if (conversationId === id) {
          conversationArchived = false;
          confirmingBannerDelete = false;
          historyNotice = `已將對話「${label}」移回使用中清單。`;
        }
        void loadConversations({ silent: true });
      }
    } catch {
      historyActionError = '目前無法更新封存狀態，請檢查網路連線後重試。';
    } finally {
      mutatingConversationId = '';
    }
  }

  async function deleteConversation(id: string) {
    if (!id || mutatingConversationId) return;
    mutatingConversationId = id;
    historyActionError = '';
    const label = conversationLabel(id);
    try {
      const res = await fetch(`/api/conversations/${encodeURIComponent(id)}`, {
        method: 'DELETE',
        headers: { Accept: 'application/json' }
      });
      if (!res.ok && res.status !== 404) {
        const data = await res.json().catch(() => ({}));
        historyActionError = describeError(data.code || '', data.message || `HTTP ${res.status}`, data.retry_after);
        return;
      }
      conversations = conversations.filter((item) => item.id !== id);
      archivedConversations = archivedConversations.filter((item) => item.id !== id);
      if (conversationId === id) {
        abandonTurn();
        turnEpoch++;
        attachmentsEpoch++;
        sending = false;
        streamingMessageId = null;
        messages = [];
        attachments = [];
        attachmentError = '';
        conversationArchived = false;
        rememberConversation('');
        pendingNewConversation = true;
      }
      historyNotice = res.status === 404 ? '該歷史對話已不存在，清單已更新。' : `已刪除對話「${label}」。`;
    } catch {
      historyActionError = '目前無法刪除對話，請檢查網路連線後重試。';
    } finally {
      mutatingConversationId = '';
    }
  }

  function startNewConversation() {
    abandonTurn();
    detailAbortController?.abort();
    turnEpoch++;
    attachmentsEpoch++;
    loadingConversationId = '';
    conversationLoadError = '';
    failedConversationId = '';
    historyNotice = '';
    historyActionError = '';
    sending = false;
    streamingMessageId = null;
    conversationArchived = false;
    confirmingBannerDelete = false;
    messages = [];
    attachments = [];
    attachmentError = '';
    rememberConversation('');
    pendingNewConversation = true;
    if (typeof window !== 'undefined' && window.matchMedia('(max-width: 1023px)').matches) {
      historyOpen = false;
    }
    composerTextarea?.focus();
  }

  function useSuggestion(text: string) {
    if (sending) return;
    tab = 'chat';
    input = text;
    if (canSend) {
      void sendMessage();
    } else {
      composerTextarea?.focus();
    }
  }

  async function copyReply(msg: ChatMessage) {
    if (!msg.text) return;
    try {
      await navigator.clipboard.writeText(msg.text);
      copiedMessageId = msg.id;
      clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        copiedMessageId = null;
      }, 1800);
    } catch {
      // Clipboard unavailable; reply text stays selectable.
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Enter' && !e.shiftKey && !isComposing && !e.isComposing) {
      e.preventDefault();
      void sendMessage();
    }
  }

  function selectTool(tool: ToolInfo) {
    selectedTool = tool;
    toolOutput = '';
    toolError = '';
    toolArgs = '{}';
  }

  async function openTools() {
    tab = 'tools';
    if (toolsState === 'ready' || toolsState === 'loading') return;
    toolsState = 'loading';
    toolsError = '';
    try {
      const res = await fetch('/api/tools', { headers: { Accept: 'application/json' } });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      tools = Array.isArray(data.tools) ? data.tools : [];
      toolsState = 'ready';
      if (tools.length && !selectedTool) selectTool(tools[0]);
    } catch {
      toolsState = 'error';
      toolsError = '目前無法載入工具清單，請稍後再試。';
    }
  }

  async function runTool() {
    if (!selectedTool || toolRunning) return;
    toolError = '';
    toolOutput = '';
    let parsed: Record<string, unknown>;
    try {
      parsed = toolArgs.trim() ? JSON.parse(toolArgs) : {};
      if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
        throw new Error('not object');
      }
    } catch {
      toolError = '參數必須是合法的 JSON 物件，例如 {"keyword":"巴龍"}。';
      return;
    }

    toolRunning = true;
    try {
      const res = await fetch('/api/tool', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: selectedTool.name, arguments: parsed })
      });
      const data = await res.json().catch(() => ({}));
      if (typeof data.requests_left_today === 'number') {
        requestsLeft = data.requests_left_today;
      }
      if (!res.ok || data.ok === false || data.code) {
        toolError = describeError(
          data.code || '',
          data.error || data.message || `HTTP ${res.status}`,
          data.retry_after
        );
      } else {
        toolOutput = typeof data.output === 'string' ? data.output : JSON.stringify(data.output, null, 2);
      }
    } catch {
      toolError = '網路連線異常，工具執行失敗。';
    } finally {
      toolRunning = false;
    }
  }
</script>

<svelte:head>
  <title>神魔 AI 對話 — tos-ai.app</title>
</svelte:head>

<div id="main" class="chat-shell flex h-[calc(100dvh-4rem)] min-h-[520px] flex-col bg-background text-foreground">
  <!-- Compact Operate Header (no duplicate BrandMark; global Navbar holds the sole logo) -->
  <header class="shrink-0 border-b border-border/80 bg-background/88 backdrop-blur-md">
    <div class="mx-auto flex w-full max-w-[1160px] flex-wrap items-center justify-between gap-2 px-3 py-2 sm:px-5">
      <div class="flex min-w-0 items-center gap-2.5 sm:gap-3">
        <div class="flex min-w-0 items-center gap-2">
          <span
            class="inline-block size-2 shrink-0 rounded-full transition-colors {metaState === 'error'
              ? 'bg-destructive'
              : sending
                ? 'bg-primary shadow-[0_0_8px_rgba(79,70,229,0.75)] motion-safe:animate-pulse'
                : 'bg-emerald-500'}"
            aria-hidden="true"
          ></span>
          <h1 class="truncate text-sm font-semibold tracking-tight text-foreground sm:text-base">
            神魔 AI 對話
          </h1>
          {#if metaState === 'ready' && meta}
            {#if meta.logged_in}
              <span class="hidden rounded-full border border-emerald-500/25 bg-emerald-500/10 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:text-emerald-300 sm:inline-flex">
                會員{meta.display_name ? ` · ${meta.display_name}` : ''}
              </span>
            {:else if meta.allow_anonymous}
              <span class="hidden rounded-full border border-border bg-muted/60 px-2 py-0.5 text-[11px] font-medium text-muted-foreground sm:inline-flex">
                匿名體驗
              </span>
            {/if}
          {/if}
        </div>

        <div
          role="tablist"
          aria-label="聊天工作區切換"
          class="inline-flex items-center rounded-xl border border-border bg-muted/45 p-0.5"
        >
          <button
            type="button"
            role="tab"
            id="tab-chat"
            aria-selected={tab === 'chat'}
            aria-controls="panel-chat"
            onclick={() => (tab = 'chat')}
            class="inline-flex min-h-10 items-center gap-1.5 rounded-[10px] px-3 text-xs font-medium transition-colors sm:text-[13px] {tab === 'chat'
              ? 'bg-card text-foreground shadow-xs dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.06)]'
              : 'text-muted-foreground hover:text-foreground'}"
          >
            <MessageSquare class="size-3.5 shrink-0" />
            <span>對話</span>
          </button>

          {#if canUseTools}
            <button
              type="button"
              role="tab"
              id="tab-tools"
              aria-selected={tab === 'tools'}
              aria-controls="panel-tools"
              onclick={openTools}
              class="inline-flex min-h-10 items-center gap-1.5 rounded-[10px] px-3 text-xs font-medium transition-colors sm:text-[13px] {tab === 'tools'
                ? 'bg-card text-foreground shadow-xs dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.06)]'
                : 'text-muted-foreground hover:text-foreground'}"
            >
              <Wrench class="size-3.5 shrink-0" />
              <span>工具遊樂場</span>
            </button>
          {/if}
        </div>
      </div>

      <div class="flex items-center gap-2">
        {#if requestsLeft !== null}
          <span
            class="inline-flex min-h-9 items-center rounded-lg border border-border/80 bg-card/70 px-2.5 text-xs tabular-nums text-muted-foreground"
            title="今日剩餘可用查詢次數"
          >
            今日剩餘 <strong class="mx-1 font-semibold text-foreground">{requestsLeft}</strong> 次
          </span>
        {/if}

        {#if meta && !meta.logged_in}
          <a
            href={loginHref()}
            class={buttonVariants({
              variant: 'outline',
              size: 'sm'
            }) + ' min-h-11 gap-1.5 px-3 text-xs'}
          >
            <LogIn class="size-3.5 shrink-0" />
            <span>登入</span>
          </a>
        {/if}

        {#if tab === 'chat'}
          <button
            type="button"
            id="history-toggle-btn"
            aria-expanded={historyOpen}
            aria-controls="history-panel"
            onclick={toggleHistory}
            class={buttonVariants({
              variant: historyOpen ? 'secondary' : 'ghost',
              size: 'sm'
            }) + ' min-h-11 gap-1.5 px-3 text-xs focus-visible:ring-2 focus-visible:ring-ring'}
            title="展開或收合歷史對話"
          >
            <History class="size-4 shrink-0" />
            <span>歷史對話</span>
          </button>

          <button
            type="button"
            onclick={startNewConversation}
            disabled={messages.length === 0 && !conversationId && attachments.length === 0}
            class={buttonVariants({
              variant: 'ghost',
              size: 'sm'
            }) + ' min-h-11 gap-1.5 px-3 text-xs text-muted-foreground hover:text-foreground disabled:opacity-40'}
            title="清空並開始新對話"
          >
            <Plus class="size-4 shrink-0" />
            <span>新對話</span>
          </button>
        {/if}
      </div>
    </div>
  </header>

  <!-- Main Operate Content -->
  <div class="mx-auto flex min-h-0 w-full max-w-[1160px] flex-1 flex-col px-3 py-3 sm:px-5 sm:py-4">
    <!-- Status Banners -->
    {#if !online}
      <div
        role="status"
        class="mb-3 flex shrink-0 items-center gap-2.5 rounded-xl border border-amber-500/35 bg-amber-500/10 px-3.5 py-2.5 text-xs text-amber-800 dark:text-amber-200"
      >
        <CircleAlert class="size-4 shrink-0" />
        <span>目前偵測不到網路連線，訊息暫時無法送出。</span>
      </div>
    {/if}

    {#if meta?.auth_error}
      <div
        role="alert"
        class="mb-3 flex shrink-0 items-start gap-2.5 rounded-xl border border-amber-500/35 bg-amber-500/10 px-3.5 py-2.5 text-xs text-amber-800 dark:text-amber-200"
      >
        <CircleAlert class="mt-0.5 size-4 shrink-0" />
        <span>帳號驗證暫時無法確認（{meta.auth_error}），目前以訪客身分瀏覽。</span>
      </div>
    {/if}

    {#if metaState === 'error'}
      <div
        role="alert"
        class="mb-3 flex shrink-0 flex-wrap items-center justify-between gap-3 rounded-xl border border-destructive/35 bg-destructive/10 px-4 py-3 text-sm text-destructive"
      >
        <span class="flex items-center gap-2">
          <CircleAlert class="size-4 shrink-0" />
          <span>{metaError}</span>
        </span>
        <button type="button" onclick={loadMeta} class={buttonVariants({ variant: 'outline', size: 'sm' }) + ' min-h-11'}>
          重試連線
        </button>
      </div>
    {:else if metaState === 'ready' && meta?.login_required}
      <div
        class="mb-3 flex shrink-0 flex-wrap items-center justify-between gap-3 rounded-xl border border-primary/30 bg-primary/10 px-4 py-3 text-sm"
      >
        <span class="text-foreground">此對話服務需要登入會員帳號才能發問與查詢背包。</span>
        <a href={loginHref()} class={buttonVariants({ variant: 'default', size: 'sm' }) + ' min-h-11 gap-1.5'}>
          <LogIn class="size-4" />
          前往登入
        </a>
      </div>
    {/if}

    {#if historyNotice}
      <div
        role="status"
        class="mb-3 flex shrink-0 items-center justify-between gap-2.5 rounded-xl border border-amber-500/35 bg-amber-500/10 px-3.5 py-2.5 text-xs text-amber-800 dark:text-amber-200"
      >
        <span class="flex items-center gap-2">
          <CircleAlert class="size-4 shrink-0" />
          <span>{historyNotice}</span>
        </span>
        <button
          type="button"
          onclick={() => (historyNotice = '')}
          aria-label="關閉提醒"
          class="inline-flex size-8 shrink-0 items-center justify-center rounded-lg transition-colors hover:bg-amber-500/15 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <X class="size-3.5" />
        </button>
      </div>
    {/if}

    {#if conversationLoadError}
      <div
        role="alert"
        class="mb-3 flex shrink-0 flex-wrap items-center justify-between gap-2.5 rounded-xl border border-destructive/35 bg-destructive/10 px-3.5 py-2.5 text-xs text-destructive"
      >
        <span class="flex items-center gap-2">
          <CircleAlert class="size-4 shrink-0" />
          <span>{conversationLoadError}</span>
        </span>
        <div class="flex items-center gap-2">
          {#if failedConversationId}
            <button
              type="button"
              onclick={() => fetchConversationDetail(failedConversationId, { force: true })}
              class="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-destructive/40 bg-background/80 px-3 text-xs font-medium text-destructive transition-colors hover:bg-destructive hover:text-destructive-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            >
              <RotateCcw class="size-3.5" />
              <span>重試</span>
            </button>
          {/if}
          <button
            type="button"
            onclick={() => {
              conversationLoadError = '';
              failedConversationId = '';
            }}
            aria-label="關閉錯誤提示"
            class="inline-flex size-9 items-center justify-center rounded-lg hover:bg-destructive/15 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <X class="size-3.5" />
          </button>
        </div>
      </div>
    {/if}

    {#if tab === 'chat'}
      <div class="flex min-h-0 flex-1 gap-4">
        {#if historyOpen}
          <!-- Desktop Left History Rail -->
          <aside
            id="history-panel"
            class="hidden w-72 shrink-0 overflow-hidden rounded-2xl border border-border bg-card/85 shadow-sm lg:flex lg:flex-col"
          >
            <ConversationHistory
              conversations={historyTab === 'archived' ? archivedConversations : conversations}
              state={historyTab === 'archived' ? archivedHistoryState : historyState}
              error={historyTab === 'archived' ? archivedHistoryError : historyError}
              activeId={conversationId}
              {loadingConversationId}
              tab={historyTab}
              archivedCount={archivedConversations.length}
              mutatingId={mutatingConversationId}
              actionError={historyActionError}
              onDismissActionError={() => (historyActionError = '')}
              onTabChange={switchHistoryTab}
              onSelect={selectConversation}
              onRetry={() =>
                historyTab === 'archived' ? loadArchivedConversations() : loadConversations()}
              onNewConversation={startNewConversation}
              onArchive={archiveConversation}
              onDelete={deleteConversation}
            />
          </aside>

          <!-- Mobile History Drawer (unmounted when closed so it never covers composer) -->
          <div
            class="fixed inset-0 z-50 flex lg:hidden"
            role="dialog"
            aria-modal="true"
            aria-label="歷史對話列表"
          >
            <button
              type="button"
              onclick={closeHistory}
              aria-label="關閉歷史對話"
              class="fixed inset-0 bg-black/55 backdrop-blur-[1px]"
            ></button>
            <div
              class="relative z-10 flex h-full w-[min(86vw,340px)] flex-col border-r border-border bg-card shadow-2xl pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)]"
            >
              <ConversationHistory
                conversations={historyTab === 'archived' ? archivedConversations : conversations}
                state={historyTab === 'archived' ? archivedHistoryState : historyState}
                error={historyTab === 'archived' ? archivedHistoryError : historyError}
                activeId={conversationId}
                {loadingConversationId}
                mobile={true}
                tab={historyTab}
                archivedCount={archivedConversations.length}
                mutatingId={mutatingConversationId}
                actionError={historyActionError}
                onDismissActionError={() => (historyActionError = '')}
                onTabChange={switchHistoryTab}
                onSelect={selectConversation}
                onRetry={() =>
                  historyTab === 'archived' ? loadArchivedConversations() : loadConversations()}
                onNewConversation={startNewConversation}
                onArchive={archiveConversation}
                onDelete={deleteConversation}
                onClose={closeHistory}
              />
            </div>
          </div>
        {/if}

        <div
          id="panel-chat"
          role="tabpanel"
          aria-labelledby="tab-chat"
          class="flex min-h-0 min-w-0 flex-1 flex-col"
        >
          {#if conversationArchived && conversationId && !loadingConversationId}
            <div
              role="status"
              class="mb-2.5 flex shrink-0 flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-muted/45 px-3.5 py-2 text-xs text-muted-foreground"
            >
              <span>此對話目前已封存；直接送出新訊息會自動解除封存並移回「使用中」。</span>
              <div class="flex flex-wrap items-center gap-1.5">
                {#if confirmingBannerDelete}
                  <button
                    type="button"
                    disabled={mutatingConversationId === conversationId}
                    onclick={() => (confirmingBannerDelete = false)}
                    class="inline-flex min-h-9 items-center rounded-lg border border-border bg-background px-2.5 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
                  >
                    取消
                  </button>
                  <button
                    type="button"
                    disabled={mutatingConversationId === conversationId}
                    onclick={() => {
                      confirmingBannerDelete = false;
                      void deleteConversation(conversationId);
                    }}
                    class="inline-flex min-h-9 items-center gap-1.5 rounded-lg bg-destructive px-2.5 text-xs font-medium text-destructive-foreground transition-colors hover:brightness-110 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
                  >
                    <Trash2 class="size-3.5" />
                    <span>確認永久刪除</span>
                  </button>
                {:else}
                  <button
                    type="button"
                    disabled={mutatingConversationId === conversationId}
                    onclick={() => archiveConversation(conversationId, false)}
                    class="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-border bg-background px-2.5 text-xs font-medium text-foreground transition-colors hover:border-primary/45 hover:text-[var(--primary-text)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
                  >
                    <ArchiveRestore class="size-3.5" />
                    <span>取消封存</span>
                  </button>
                  <button
                    type="button"
                    disabled={mutatingConversationId === conversationId}
                    onclick={() => (confirmingBannerDelete = true)}
                    class="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-destructive/35 bg-destructive/10 px-2.5 text-xs font-medium text-destructive transition-colors hover:bg-destructive hover:text-destructive-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
                  >
                    <Trash2 class="size-3.5" />
                    <span>刪除</span>
                  </button>
                {/if}
              </div>
            </div>
          {/if}
          <!-- Scrollable Message Viewport -->
          <div
            bind:this={messagesViewport}
            role="log"
            aria-label="對話記錄"
            aria-live="polite"
            aria-relevant="additions text"
            class="chat-scroll min-h-0 flex-1 overflow-y-auto scroll-smooth pr-2 sm:pr-2.5"
          >
            {#if loadingConversationId}
              <div class="mx-auto flex w-full max-w-[74ch] flex-col gap-5 py-4" aria-busy="true" aria-label="載入歷史對話內容">
                <div class="flex justify-end">
                  <div class="h-12 w-3/5 rounded-2xl bg-primary/15 motion-safe:animate-pulse"></div>
                </div>
                <div class="space-y-2.5">
                  <div class="h-4 w-28 rounded bg-muted/70 motion-safe:animate-pulse"></div>
                  <div class="h-4 w-full rounded bg-muted/55 motion-safe:animate-pulse"></div>
                  <div class="h-4 w-11/12 rounded bg-muted/55 motion-safe:animate-pulse"></div>
                  <div class="h-24 w-full rounded-xl bg-muted/40 motion-safe:animate-pulse"></div>
                </div>
              </div>
            {:else if messages.length === 0}
            <!-- Quiet Operate Empty State -->
            <div class="mx-auto flex h-full w-full max-w-[74ch] flex-col justify-center py-6 sm:py-10">
              <div class="mb-6 space-y-2">
                <div class="inline-flex items-center gap-2 rounded-full border border-primary/25 bg-primary/10 px-3 py-1 text-xs font-medium text-[var(--primary-text)]">
                  <Sparkles class="size-3.5" />
                  <span>即時資料檢索 · 背包健檢 · 攻略圖卡</span>
                </div>
                <h2 class="text-xl font-semibold tracking-tight text-foreground sm:text-2xl">
                  今天想解哪一關，或查哪組隊伍？
                </h2>
                <p class="max-w-[58ch] text-sm leading-relaxed text-muted-foreground">
                  可直接輸入關卡名稱、技能機制或貼上 1–2 張背包／敵技截圖。解答會將查證過程與最終打法分層呈現，方便實戰快速對照。
                </p>
              </div>

              <div class="grid gap-2.5 sm:grid-cols-2" role="group" aria-label="起始提示詞">
                {#each starterPrompts as item (item.text)}
                  <button
                    type="button"
                    onclick={() => useSuggestion(item.text)}
                    disabled={sending || metaState === 'loading'}
                    class="group flex min-h-14 flex-col items-start justify-center gap-1 rounded-xl border border-border bg-card/85 px-4 py-3 text-left transition-all hover:border-primary/45 hover:bg-accent/55 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
                  >
                    <span class="text-[11px] font-medium tracking-wide text-[var(--primary-text)]">
                      {item.category}
                    </span>
                    <span class="text-sm font-medium leading-snug text-foreground">
                      {item.text}
                    </span>
                  </button>
                {/each}
              </div>

              {#if metaState === 'ready' && meta?.allow_anonymous && !meta.logged_in}
                <p class="mt-4 text-xs text-muted-foreground">
                  提示：目前為匿名體驗模式（每日次數較少）；
                  <a href={loginHref()} class="underline underline-offset-4 hover:text-foreground">登入會員並匯入背包</a>
                  後即可依你的牛棚量身配隊。
                </p>
              {/if}
            </div>
          {:else}
            <div class="mx-auto flex w-full max-w-[74ch] flex-col gap-6 pb-5 pt-2">
              {#each messages as message, idx (message.id)}
                {#if message.role === 'user'}
                  <article class="flex justify-end">
                    <div
                      class="max-w-[88%] rounded-2xl rounded-br-md border border-primary/25 bg-primary/10 px-4 py-2.5 text-sm leading-relaxed text-foreground shadow-xs dark:border-indigo-400/25 dark:bg-indigo-500/15 sm:max-w-[78%]"
                    >
                      {#if message.images?.length}
                        <div class="mb-2 flex flex-wrap gap-2">
                          {#each message.images as src, imgIdx (imgIdx)}
                            <img
                              {src}
                              alt="使用者上傳圖片"
                              class="max-h-44 max-w-[210px] rounded-xl border border-border/80 object-cover"
                            />
                          {/each}
                        </div>
                      {/if}
                      {#if message.text}
                        <div class="whitespace-pre-wrap break-words">{message.text}</div>
                      {/if}
                    </div>
                  </article>
                {:else}
                  {@const isStreamingTurn = sending && streamingMessageId === message.id}
                  {@const parts = partitionAssistantContent(message.text)}
                  {@const combinedProcess = [message.streamTrace?.trim(), parts.processText]
                    .filter(Boolean)
                    .join('\n\n')}
                  {@const hasProcess = Boolean(combinedProcess)}
                  {@const progressSteps = message.progress ?? []}
                  {@const hasProgress = progressSteps.length > 0}
                  {@const elapsedSecs =
                    isStreamingTurn && message.startedAt
                      ? Math.max(0, Math.floor((nowTick - message.startedAt) / 1000))
                      : 0}
                  {@const showPartialPill =
                    parts.hasPartial && !isStreamingTurn && !parts.answerText.includes('[partial]')}
                  {@const processStepCount =
                    parts.processItems ||
                    (combinedProcess ? combinedProcess.split(/\n+/).filter((l) => l.trim()).length : 0)}

                  <article class="group/turn flex flex-col gap-3 border-b border-border/45 pb-6 last:border-b-0 last:pb-2">
                    <!-- Assistant Turn Meta Header (no BrandMark icon) -->
                    <div class="flex flex-wrap items-center justify-between gap-2">
                      <div class="flex flex-wrap items-center gap-2">
                        <span
                          class="inline-block size-2 rounded-full {message.error
                            ? 'bg-destructive'
                            : isStreamingTurn
                              ? 'bg-primary motion-safe:animate-pulse'
                              : 'bg-indigo-500 dark:bg-indigo-400'}"
                          aria-hidden="true"
                        ></span>
                        <span class="text-xs font-semibold tracking-wide text-foreground">神魔 AI</span>

                        {#if isStreamingTurn}
                          <span class="inline-flex items-center gap-1 rounded-full border border-primary/25 bg-primary/10 px-2 py-0.5 text-[11px] font-medium text-[var(--primary-text)]">
                            推演中
                          </span>
                          <span
                            class="inline-flex items-center rounded-full border border-border bg-background/70 px-2 py-0.5 text-[11px] tabular-nums text-muted-foreground"
                            title={`已等待 ${elapsedSecs} 秒`}
                          >
                            {elapsedSecs}s
                          </span>
                        {/if}

                        {#if showPartialPill}
                          <span
                            class="inline-flex items-center rounded-full border border-amber-500/35 bg-amber-500/10 px-2 py-0.5 text-[11px] font-semibold text-amber-700 dark:text-amber-300"
                            title="部分步驟仍在待補或待查狀態"
                          >
                            含未完成事項
                          </span>
                        {/if}

                        {#if message.stopped}
                          <span class="inline-flex items-center rounded-full border border-border bg-muted/70 px-2 py-0.5 text-[11px] text-muted-foreground">
                            已停止
                          </span>
                        {/if}

                        {#if message.recovered}
                          <span
                            class="inline-flex items-center rounded-full border border-emerald-500/35 bg-emerald-500/10 px-2 py-0.5 text-[11px] font-semibold text-emerald-700 dark:text-emerald-300"
                            title="串流中斷後已從伺服器取回這回合的回覆"
                          >
                            已取回伺服器回覆
                          </span>
                        {/if}
                      </div>

                      {#if message.text && !isStreamingTurn && !message.stopped}
                        <div class="flex items-center gap-1 opacity-100 transition-opacity sm:opacity-0 sm:group-hover/turn:opacity-100 sm:focus-within:opacity-100">
                          <button
                            type="button"
                            onclick={() => copyReply(message)}
                            class="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-transparent px-2.5 text-xs text-muted-foreground transition-colors hover:border-border hover:bg-card hover:text-foreground"
                            aria-label="複製整段回覆"
                          >
                            {#if copiedMessageId === message.id}
                              <Check class="size-3.5 text-emerald-500" />
                              <span class="text-emerald-600 dark:text-emerald-400">已複製</span>
                            {:else}
                              <Copy class="size-3.5" />
                              <span>複製</span>
                            {/if}
                          </button>
                        </div>
                      {/if}
                    </div>

                    <!-- Live Streaming Progress Pill -->
                    {#if isStreamingTurn && (message.status || (!parts.answerText && !combinedProcess))}
                      <div
                        class="flex items-center gap-2.5 rounded-xl border border-primary/25 bg-primary/[0.06] px-3.5 py-2 text-xs text-foreground"
                        role="status"
                        aria-live="polite"
                      >
                        <LoaderCircle class="size-3.5 shrink-0 text-[var(--primary-text)] motion-safe:animate-spin" />
                        <span class="min-w-0 flex-1 truncate">
                          {message.status ?? '正在查詢關卡資料與驗證條件…'}
                        </span>
                        <span class="runestone-bar" aria-hidden="true">
                          {#each runeElements as el, i (el)}
                            <span class="runestone-dot is-active" style={`--rune-i:${i}`}></span>
                          {/each}
                        </span>
                      </div>
                    {/if}

                    <!-- Layered Thinking / Process Drawer (Expanded while streaming, auto-collapsed after done) -->
                    {#if hasProcess || isStreamingTurn}
                      <details
                        class="group/think w-full rounded-xl border border-border/80 bg-muted/35 dark:bg-zinc-900/55"
                        open={isStreamingTurn}
                      >
                        <summary
                          class="flex min-h-11 cursor-pointer list-none items-center justify-between gap-2 px-3.5 py-2 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground [&::-webkit-details-marker]:hidden"
                        >
                          <span class="flex min-w-0 items-center gap-2">
                            <ListChecks class="size-4 shrink-0 text-[var(--primary-text)]" />
                            <span class="truncate">
                              {isStreamingTurn
                                ? hasProcess
                                  ? '即時查證與思考過程'
                                  : '即時進度'
                                : '查證與過程紀錄'}
                            </span>
                            {#if processStepCount + progressSteps.length > 0}
                              <span class="rounded-full border border-border bg-background/70 px-2 py-0.5 text-[11px] tabular-nums text-muted-foreground">
                                {processStepCount + progressSteps.length} 項
                              </span>
                            {/if}
                            {#if parts.hasPartial && !parts.answerText.includes('[partial]')}
                              <span class="rounded-full border border-amber-500/35 bg-amber-500/10 px-2 py-0.5 text-[10px] font-semibold text-amber-700 dark:text-amber-300">
                                含未完成
                              </span>
                            {/if}
                          </span>
                          <ChevronDown class="size-4 shrink-0 text-muted-foreground transition-transform duration-200 group-open/think:rotate-180" />
                        </summary>
                        <div class="border-t border-border/70 px-3.5 py-3">
                          {#if hasProgress}
                            <div class={hasProcess ? 'mb-3' : ''}>
                              <p class="mb-2 text-[11px] text-muted-foreground">
                                進度（僅顯示狀態標籤，不含思考內容）
                              </p>
                              <ol class="space-y-1.5">
                                {#each progressSteps as step, stepIdx (stepIdx)}
                                  {@const stepSecs = message.startedAt
                                    ? Math.max(0, Math.round((step.at - message.startedAt) / 1000))
                                    : 0}
                                  {@const stepActive =
                                    isStreamingTurn && stepIdx === progressSteps.length - 1}
                                  <li class="flex items-start gap-2 text-xs leading-relaxed">
                                    {#if stepActive}
                                      <LoaderCircle
                                        class="mt-0.5 size-3 shrink-0 text-[var(--primary-text)] motion-safe:animate-spin"
                                        aria-hidden="true"
                                      />
                                    {:else}
                                      <Check
                                        class="mt-0.5 size-3 shrink-0 text-emerald-500"
                                        aria-hidden="true"
                                      />
                                    {/if}
                                    <span
                                      class="min-w-0 flex-1 break-words {stepActive
                                        ? 'text-foreground'
                                        : 'text-muted-foreground'}"
                                    >
                                      {step.text}
                                    </span>
                                    <span
                                      class="shrink-0 text-[11px] tabular-nums text-muted-foreground"
                                    >
                                      +{stepSecs}s
                                    </span>
                                  </li>
                                {/each}
                              </ol>
                            </div>
                          {/if}
                          {#if hasProcess}
                            <ChatMarkdown text={combinedProcess} processMode={true} />
                          {/if}
                        </div>
                      </details>
                    {/if}

                    <!-- Main Editorial Answer Surface (68ch prose measure) -->
                    {#if parts.answerText}
                      <div class="max-w-[68ch]">
                        <ChatMarkdown text={parts.answerText} />
                      </div>
                    {/if}

                    <!-- Generated Strategy Cards -->
                    {#if message.cards?.length}
                      <div class="grid w-full gap-3 {message.cards.length > 1 ? 'sm:grid-cols-2' : 'grid-cols-1'}">
                        {#each message.cards as card, cardIdx (cardIdx)}
                          <figure class="overflow-hidden rounded-xl border border-border bg-card shadow-sm">
                            <img
                              src={card.src}
                              alt="攻略圖卡：{card.name}"
                              class="max-h-[420px] w-full bg-background/60 object-contain"
                              loading="lazy"
                            />
                            <figcaption class="flex items-center justify-between gap-2 border-t border-border bg-muted/30 px-3 py-2 text-xs text-muted-foreground">
                              <span class="truncate font-medium text-foreground">{card.name || '攻略圖卡'}</span>
                              <a
                                href={card.src}
                                download={card.name}
                                onclick={(e) => downloadCard(e, card)}
                                class="inline-flex min-h-9 shrink-0 items-center gap-1 rounded-lg border border-border bg-background px-2.5 text-xs font-medium text-foreground transition-colors hover:border-primary/45 hover:text-[var(--primary-text)]"
                              >
                                <Download class="size-3.5" />
                                <span>下載</span>
                              </a>
                            </figcaption>
                          </figure>
                        {/each}
                      </div>
                    {/if}

                    <!-- Error State + One-Click Retry -->
                    {#if message.error}
                      <div
                        role="alert"
                        class="flex max-w-[68ch] flex-wrap items-center justify-between gap-2.5 rounded-xl border border-destructive/35 bg-destructive/10 px-3.5 py-2.5 text-xs text-destructive"
                      >
                        <span class="flex items-center gap-2">
                          <CircleAlert class="size-4 shrink-0" />
                          <span>
                            {message.error}
                            {#if message.error.includes('登入')}
                              <a href={loginHref()} class="ml-1.5 font-medium underline underline-offset-2 hover:opacity-80">前往登入</a>
                            {/if}
                          </span>
                        </span>
                        {#if (message.prompt || message.retryImages?.length) && !sending && messages[messages.length - 1]?.id === message.id}
                          <button
                            type="button"
                            onclick={() => retryMessage(message)}
                            class="inline-flex min-h-10 items-center gap-1.5 rounded-lg border border-destructive/40 bg-background/80 px-3 text-xs font-medium text-destructive transition-colors hover:bg-destructive hover:text-destructive-foreground"
                          >
                            <RotateCcw class="size-3.5" />
                            <span>重新送出</span>
                          </button>
                        {/if}
                      </div>
                    {:else if message.stopped && (message.prompt || message.retryImages?.length) && !sending && messages[messages.length - 1]?.id === message.id}
                      <div class="flex items-center gap-2">
                        <button
                          type="button"
                          onclick={() => retryMessage(message)}
                          class="inline-flex min-h-10 items-center gap-1.5 rounded-lg border border-border bg-card px-3 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
                        >
                          <RotateCcw class="size-3.5" />
                          <span>重新提問</span>
                        </button>
                      </div>
                    {/if}
                  </article>
                {/if}
              {/each}
            </div>
          {/if}
        </div>

        <!-- Follow-up Quick Prompt Strip -->
        {#if messages.length > 0 && canSend && !sending}
          <div role="group" aria-label="後續提示詞" class="mx-auto flex w-full max-w-[74ch] shrink-0 gap-1.5 overflow-x-auto border-t border-border/45 pb-2 pt-2.5 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
            {#each followUpChips as chip (chip)}
              <button
                type="button"
                onclick={() => useSuggestion(chip)}
                class="inline-flex min-h-9 shrink-0 items-center rounded-full border border-border/80 bg-card/75 px-3 text-xs text-muted-foreground transition-colors hover:border-primary/45 hover:bg-accent/60 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                {chip}
              </button>
            {/each}
          </div>
        {/if}

        <!-- Tactical Composer Dock (Signature Element) -->
        <div class="mx-auto w-full max-w-[74ch] shrink-0 pt-1 pb-[max(0.25rem,env(safe-area-inset-bottom))]">
          <input
            bind:this={fileInput}
            type="file"
            accept="image/jpeg,image/png,.jpg,.jpeg,.png"
            multiple
            class="hidden"
            onchange={onFilesSelected}
          />

          {#if attachmentError}
            <p role="alert" class="mb-1.5 flex items-center gap-1.5 text-xs text-destructive">
              <CircleAlert class="size-3.5 shrink-0" />
              <span>{attachmentError}</span>
            </p>
          {/if}

          {#if attachments.length > 0}
            <div class="mb-2 flex flex-wrap gap-2">
              {#each attachments as item (item.id)}
                <div class="flex items-center gap-2 rounded-xl border border-border bg-card py-1.5 pl-1.5 pr-1.5 shadow-xs">
                  <img
                    src={item.preview}
                    alt={item.name}
                    class="size-10 shrink-0 rounded-lg object-cover"
                  />
                  <div class="min-w-0 max-w-[140px]">
                    <p class="truncate text-xs font-medium text-foreground">{item.name}</p>
                    <p class="text-[11px] tabular-nums text-muted-foreground">
                      {Math.max(1, Math.round(item.size / 1024))} KB
                    </p>
                  </div>
                  <button
                    type="button"
                    onclick={() => removeAttachment(item.id)}
                    aria-label="移除圖片 {item.name}"
                    class="inline-flex size-10 shrink-0 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
                  >
                    <X class="size-4" />
                  </button>
                </div>
              {/each}
            </div>
          {/if}

          <form
            onsubmit={(e) => {
              e.preventDefault();
              void sendMessage();
            }}
            class="rounded-2xl border border-border bg-card shadow-md shadow-zinc-950/[0.04] transition-colors focus-within:border-primary/60 focus-within:ring-2 focus-within:ring-ring/25 dark:shadow-[0_10px_28px_rgba(0,0,0,0.45),inset_0_1px_0_rgba(255,255,255,0.05)]"
          >
            <div class="flex items-end gap-2 px-2.5 pb-2 pt-2.5 sm:px-3">
              <button
                type="button"
                onclick={openPicker}
                disabled={!canSend || sending || attachments.length >= maxImages}
                aria-label="上傳圖片（JPG/PNG，最多 2 張）"
                title="上傳圖片（最多 2 張 JPG/PNG，亦可直接貼上截圖）"
                class="inline-flex size-11 shrink-0 items-center justify-center rounded-xl border border-border/80 bg-background/70 text-muted-foreground transition-colors hover:border-primary/45 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-40"
              >
                <ImagePlus class="size-4" />
              </button>

              <label for="chat-input" class="sr-only">輸入神魔問題或貼上截圖</label>
              <textarea
                bind:this={composerTextarea}
                id="chat-input"
                bind:value={input}
                rows="1"
                maxlength={maxChars}
                disabled={!canSend && metaState === 'ready'}
                onkeydown={handleKeydown}
                onpaste={onComposerPaste}
                oncompositionstart={() => (isComposing = true)}
                oncompositionend={() => (isComposing = false)}
                placeholder={meta?.login_required
                  ? '請先登入帳號後開始發問…'
                  : '輸入關卡、隊長或敵技問題…'}
                class="max-h-44 min-h-11 flex-1 resize-none bg-transparent py-2.5 text-sm leading-relaxed text-foreground placeholder:text-muted-foreground focus:outline-none disabled:cursor-not-allowed disabled:opacity-60"
              ></textarea>

              {#if sending}
                <button
                  type="button"
                  onclick={stopStreaming}
                  aria-label="停止產生"
                  title="停止產生"
                  class="inline-flex size-11 shrink-0 items-center justify-center rounded-xl border border-destructive/40 bg-destructive/15 text-destructive transition-colors hover:bg-destructive hover:text-destructive-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <Square class="size-4 fill-current" />
                </button>
              {:else}
                <button
                  type="submit"
                  disabled={!hasComposerContent || !canSend || !online}
                  aria-label="送出訊息"
                  title="送出訊息（Enter）"
                  class="inline-flex size-11 shrink-0 items-center justify-center rounded-xl bg-primary text-primary-foreground shadow-sm transition-all hover:brightness-110 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed disabled:bg-muted disabled:text-muted-foreground disabled:shadow-none"
                >
                  <ArrowUp class="size-4" />
                </button>
              {/if}
            </div>

            <!-- Composer Telemetry Footer (5-Runestone Bar + Counter) -->
            <div class="flex items-center justify-between gap-2 border-t border-border/60 px-3.5 py-1.5 text-[11px] text-muted-foreground">
              <span class="truncate">
                {#if preparingCount > 0}
                  圖片處理中…
                {:else}
                  <span class="hidden sm:inline">Enter 送出 · Shift+Enter 換行 · </span>圖片上限 2 張（5 MB）
                {/if}
              </span>
              <div class="flex items-center gap-3">
                <span class="runestone-bar" title={sending ? 'AI 推演執行中' : '待機就緒'} aria-hidden="true">
                  {#each runeElements as el, i (el)}
                    <span class="runestone-dot {sending ? 'is-active' : ''}" style={`--rune-i:${i}`}></span>
                  {/each}
                </span>
                <span
                  class="tabular-nums {charRatio >= 0.9
                    ? 'font-medium text-amber-600 dark:text-amber-400'
                    : ''}"
                >
                  {charCount}/{maxChars}
                </span>
              </div>
            </div>
          </form>

          <p class="mt-1.5 px-1 text-center text-[11px] text-muted-foreground">
            回答與配隊建議由 AI 結合資料庫產生，實戰前請覆核關鍵敵技與回合數。
          </p>
        </div>
        </div>
      </div>
    {:else}
      <ToolsPlayground
        {tools}
        {toolsState}
        {toolsError}
        {selectedTool}
        bind:toolArgs
        {toolOutput}
        {toolError}
        {toolRunning}
        {requestsLeft}
        onRetryLoad={openTools}
        onSelectTool={selectTool}
        onRunTool={runTool}
      />
    {/if}
  </div>
</div>

<style>
  .runestone-bar {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .runestone-dot {
    width: 6px;
    height: 6px;
    border-radius: 999px;
    opacity: 0.38;
    transition: opacity 200ms ease, transform 200ms ease;
  }

  .runestone-dot:nth-child(1) {
    background: #38bdf8;
  }

  .runestone-dot:nth-child(2) {
    background: #fb7185;
  }

  .runestone-dot:nth-child(3) {
    background: #4ade80;
  }

  .runestone-dot:nth-child(4) {
    background: #facc15;
  }

  .runestone-dot:nth-child(5) {
    background: #a78bfa;
  }

  .runestone-dot.is-active {
    opacity: 0.95;
    animation: runePulse 1.15s ease-in-out infinite;
    animation-delay: calc(var(--rune-i, 0) * 140ms);
  }

  @keyframes runePulse {
    0%,
    100% {
      opacity: 0.35;
      transform: scale(0.88);
    }
    50% {
      opacity: 1;
      transform: scale(1.22);
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .runestone-dot.is-active {
      animation: none;
      opacity: 0.85;
      transform: none;
    }
  }
</style>
