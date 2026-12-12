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
  let online = $state(true);
  let isComposing = $state(false);
  let copiedMessageId: number | null = $state(null);

  let abortController: AbortController | null = null;
  let detailAbortController: AbortController | null = null;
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
    if (restoredId) {
      void fetchConversationDetail(restoredId, { silentNotFound: true });
    }
    return () => {
      abortController?.abort();
      detailAbortController?.abort();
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

  function rememberConversation(id: string) {
    conversationId = id;
    try {
      if (id) localStorage.setItem(convStorageKey, id);
      else localStorage.removeItem(convStorageKey);
    } catch {
      // Ignore storage errors.
    }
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

  async function addFiles(files: FileList | File[]) {
    attachmentError = '';
    for (const file of files) {
      if (attachments.length >= maxImages) {
        attachmentError = `每次最多附上 ${maxImages} 張圖片。`;
        break;
      }
      if (file.type !== 'image/jpeg' && file.type !== 'image/png') {
        attachmentError = '僅支援 JPG 或 PNG 格式圖片。';
        continue;
      }
      if (file.size > maxImageBytes) {
        attachmentError = '單張圖片不可超過 5 MB。';
        continue;
      }
      try {
        const dataUrl = await readAsDataURL(file);
        const comma = dataUrl.indexOf(',');
        const b64 = comma >= 0 ? dataUrl.slice(comma + 1) : '';
        if (!b64) {
          attachmentError = '圖片讀取失敗，請換一張再試。';
          continue;
        }
        attachments.push({
          id: nextAttachmentId++,
          name: file.name || 'image',
          mediaType: file.type,
          size: file.size,
          data: b64,
          preview: dataUrl
        });
      } catch {
        attachmentError = '圖片讀取失敗，請重試。';
      }
    }
  }

  function readAsDataURL(file: File): Promise<string> {
    return new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result || ''));
      reader.onerror = () => reject(reader.error || new Error('read failed'));
      reader.readAsDataURL(file);
    });
  }

  function removeAttachment(id: number) {
    attachments = attachments.filter((item) => item.id !== id);
    attachmentError = '';
  }

  async function sendMessage() {
    const text = input.trim();
    if ((!text && attachments.length === 0) || sending || metaState === 'loading') return;
    if (!canSend) {
      pushMessage({
        id: nextId++,
        role: 'assistant',
        text: '',
        error: describeError('login_required', '')
      });
      return;
    }

    const picked = attachments.slice();
    const outgoingImages: AskImage[] = picked.map((item) => ({
      media_type: item.mediaType,
      data: item.data
    }));
    const previewUrls = picked.map((item) => item.preview);

    attachmentError = '';
    input = '';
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
    if (sending) return;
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
    const wasNewConv = pendingNewConversation;
    pendingNewConversation = false;

    let answer: ChatMessage;
    if (reuseAnswer) {
      reuseAnswer.text = '';
      reuseAnswer.streamTrace = undefined;
      reuseAnswer.cards = undefined;
      reuseAnswer.error = undefined;
      reuseAnswer.stopped = false;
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
    streamingMessageId = answer.id;
    scrollToBottom('smooth', true);

    abortController = new AbortController();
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
        signal: abortController.signal
      });

      const contentType = res.headers.get('content-type') || '';
      if (contentType.includes('text/event-stream') && res.body) {
        const completed = await readSSE(res.body, answer);
        if (!completed && !answer.error) {
          answer.error = '連線中斷，沒有收到完整回覆，請重試。';
        }
      } else {
        const data = await res.json().catch(() => ({}));
        if (!res.ok || data.code) {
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
        answer.stopped = true;
        if (!answer.text.trim()) answer.text = '（已停止產生）';
      } else {
        answer.error = '網路連線異常，請確認網路狀態後重試。';
      }
    } finally {
      answer.status = undefined;
      streamingMessageId = null;
      sending = false;
      abortController = null;
      if (!conversationId && wasNewConv) {
        // Keep the new-conversation flag intact until the server actually issues a conversation id.
        pendingNewConversation = true;
      }
      scrollToBottom('instant', true);
    }
  }

  async function readSSE(stream: ReadableStream<Uint8Array>, answer: ChatMessage): Promise<boolean> {
    const reader = stream.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    let completed = false;

    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });

      let sep: number;
      while ((sep = buffer.indexOf('\n\n')) !== -1) {
        const frame = buffer.slice(0, sep);
        buffer = buffer.slice(sep + 2);
        if (handleFrame(frame, answer)) completed = true;
      }
    }
    if (buffer.trim() && handleFrame(buffer, answer)) {
      completed = true;
    }
    return completed;
  }

  function handleFrame(frame: string, answer: ChatMessage): boolean {
    let event = 'message';
    const dataLines: string[] = [];
    for (const rawLine of frame.split('\n')) {
      const line = rawLine.replace(/\r$/, '');
      if (line.startsWith(':')) continue;
      if (line.startsWith('event:')) event = line.slice(6).trim();
      else if (line.startsWith('data:')) dataLines.push(line.slice(5).trimStart());
    }
    if (dataLines.length === 0) return false;
    try {
      const payload = JSON.parse(dataLines.join('\n'));
      return handleEvent(event, payload, answer);
    } catch {
      return false;
    }
  }

  function handleEvent(event: string, data: Record<string, unknown>, answer: ChatMessage): boolean {
    if (event === 'delta' && typeof data.t === 'string') {
      answer.status = undefined;
      answer.text += data.t;
      scrollToBottom();
      return false;
    }
    if (event === 'status' && typeof data.t === 'string') {
      answer.status = data.t;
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
    if (done.conversation_id) rememberConversation(done.conversation_id);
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

  async function fetchConversationDetail(id: string, opts?: { silentNotFound?: boolean }) {
    if (!id) return;
    abortController?.abort();
    detailAbortController?.abort();
    const controller = new AbortController();
    detailAbortController = controller;

    sending = false;
    streamingMessageId = null;
    loadingConversationId = id;
    conversationLoadError = '';
    failedConversationId = '';
    if (!opts?.silentNotFound) historyNotice = '';
    attachmentError = '';
    attachments = [];

    try {
      const res = await fetch(`/api/conversations/${encodeURIComponent(id)}`, {
        headers: { Accept: 'application/json' },
        signal: controller.signal
      });
      if (res.status === 404) {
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

      const mapped = mapConversationMessages(data?.messages, nextId);
      messages = mapped.messages;
      nextId = mapped.nextId;
      conversationArchived = typeof data?.archived_at === 'string' && data.archived_at.length > 0;
      confirmingBannerDelete = false;
      rememberConversation(typeof data?.id === 'string' && data.id ? data.id : id);
      pendingNewConversation = false;
      tab = 'chat';
      scrollToBottom('instant', true);
    } catch (err) {
      if ((err as Error).name === 'AbortError') return;
      if (opts?.silentNotFound) {
        rememberConversation('');
      } else {
        conversationLoadError = '無法載入這筆歷史對話，請重試。';
        failedConversationId = id;
      }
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
          abortController?.abort();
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
        abortController?.abort();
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
    abortController?.abort();
    detailAbortController?.abort();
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
              onclick={() => selectConversation(failedConversationId)}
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
                    {#if hasProcess}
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
                              {isStreamingTurn ? '即時查證與思考過程' : '查證與過程紀錄'}
                            </span>
                            {#if processStepCount > 0}
                              <span class="rounded-full border border-border bg-background/70 px-2 py-0.5 text-[11px] tabular-nums text-muted-foreground">
                                {processStepCount} 項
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
                          <ChatMarkdown text={combinedProcess} processMode={true} />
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
                        {#if (message.prompt || message.retryImages?.length) && !sending}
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
                    {:else if message.stopped && (message.prompt || message.retryImages?.length) && !sending}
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
                <span class="hidden sm:inline">Enter 送出 · Shift+Enter 換行 · </span>圖片上限 2 張（5 MB）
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
