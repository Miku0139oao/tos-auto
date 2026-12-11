<script lang="ts">
  import { onMount } from 'svelte';
  import ArrowUp from 'lucide-svelte/icons/arrow-up';
  import CircleAlert from 'lucide-svelte/icons/circle-alert';
  import ImagePlus from 'lucide-svelte/icons/image-plus';
  import LoaderCircle from 'lucide-svelte/icons/loader-circle';
  import LogIn from 'lucide-svelte/icons/log-in';
  import MessageSquare from 'lucide-svelte/icons/message-square';
  import Plus from 'lucide-svelte/icons/plus';
  import RotateCcw from 'lucide-svelte/icons/rotate-ccw';
  import Sparkles from 'lucide-svelte/icons/sparkles';
  import Square from 'lucide-svelte/icons/square';
  import Terminal from 'lucide-svelte/icons/terminal';
  import Wrench from 'lucide-svelte/icons/wrench';
  import X from 'lucide-svelte/icons/x';
  import BrandMark from '#lib/components/BrandMark.svelte';
  import { buttonVariants } from '#lib/components/ui/button/index.js';

  interface Meta {
    allow_anonymous: boolean;
    allow_anonymous_playground: boolean;
    logged_in: boolean;
    login_required: boolean;
    login_url: string;
    max_message_chars: number;
    display_name?: string;
    auth_error?: string;
  }

  interface ToolInfo {
    name: string;
    description: string;
    read_only: boolean;
    parameters: unknown;
  }

  interface ChatMessage {
    id: number;
    role: 'user' | 'assistant';
    text: string;
    error?: string;
    stopped?: boolean;
    images?: string[];
    /** Progress label from the server (status events) shown while the turn runs. */
    status?: string;
  }

  interface AskImage {
    media_type: 'image/jpeg' | 'image/png';
    data: string;
  }

  interface Attachment {
    id: number;
    name: string;
    mediaType: 'image/jpeg' | 'image/png';
    size: number;
    data: string;
    preview: string;
  }

  interface AskDone {
    reply: string;
    conversation_id: string;
    requests_left_today: number | null;
    logged_in: boolean;
  }

  interface AskError {
    code: string;
    message: string;
    retry_after?: number;
  }

  let meta = $state<Meta | null>(null);
  let metaState = $state<'loading' | 'ready' | 'offline'>('loading');
  let tab = $state<'chat' | 'tools'>('chat');
  let messages = $state<ChatMessage[]>([]);
  let input = $state('');
  let sending = $state(false);
  let conversationId = $state<string | null>(null);
  let requestsLeft = $state<number | null>(null);
  let scroller: HTMLDivElement | undefined = $state();
  let composer: HTMLTextAreaElement | undefined = $state();
  let fileInput: HTMLInputElement | undefined = $state();
  let nextID = 1;
  let inFlight: AbortController | null = null;

  // 圖片附件：最多 2 張 JPG／PNG、單張 ≤5 MB（與 go-agent /api/ask 契約一致）。
  const maxImages = 2;
  const maxImageBytes = 5 * 1024 * 1024;
  let attachments = $state<Attachment[]>([]);
  let attachError = $state('');
  let nextAttachmentID = 1;

  // 工具遊樂場
  let tools = $state<ToolInfo[]>([]);
  let toolsState = $state<'idle' | 'loading' | 'ready' | 'error'>('idle');
  let toolsError = $state('');
  let selectedTool = $state<ToolInfo | null>(null);
  let toolArgs = $state('{}');
  let toolOutput = $state('');
  let toolError = $state('');
  let toolRunning = $state(false);

  const loginURL = $derived(meta?.login_url || 'https://tos-ai.app/login');
  const accountURL = 'https://tos-ai.app/account';
  const maxChars = $derived(meta?.max_message_chars ?? 4000);

  const suggestions = [
    '五屬盾缺一屬會回血嗎？該怎麼解最穩？',
    '幫我查「立志登塔」每一波的敵技與應對。',
    '用我的背包排出可以打這關的隊伍。'
  ];

  onMount(() => {
    try {
      const saved = localStorage.getItem('tosai.chat.conversation');
      if (saved) conversationId = saved;
    } catch {
      // 無法存取儲存空間時，本次對話仍可進行（不續接）。
    }
    void loadMeta();
  });

  async function loadMeta() {
    try {
      const res = await fetch('/api/meta', { headers: { Accept: 'application/json' } });
      if (!res.ok) throw new Error(String(res.status));
      meta = (await res.json()) as Meta;
      metaState = 'ready';
    } catch {
      metaState = 'offline';
    }
  }

  function rememberConversation(id: string | null) {
    conversationId = id;
    try {
      if (id) localStorage.setItem('tosai.chat.conversation', id);
      else localStorage.removeItem('tosai.chat.conversation');
    } catch {
      // 忽略儲存失敗。
    }
  }

  function scrollToBottom() {
    queueMicrotask(() => {
      if (scroller) scroller.scrollTop = scroller.scrollHeight;
    });
  }

  function pushMessage(role: ChatMessage['role'], text = ''): ChatMessage {
    const message: ChatMessage = { id: nextID++, role, text };
    messages.push(message);
    scrollToBottom();
    // Return the array element, not the raw object: messages is $state, so
    // only mutations through its proxy are reactive. Returning `message`
    // makes every later answer.text/error write invisible to the DOM.
    return messages[messages.length - 1];
  }

  function pickImages() {
    fileInput?.click();
  }

  async function onFilesSelected(event: Event) {
    const input = event.currentTarget as HTMLInputElement;
    await addFiles(Array.from(input.files ?? []));
    input.value = '';
  }

  async function onComposerPaste(event: ClipboardEvent) {
    const files = Array.from(event.clipboardData?.items ?? [])
      .filter((item) => item.kind === 'file')
      .map((item) => item.getAsFile())
      .filter((file): file is File => file !== null);
    if (!files.length) return;
    event.preventDefault();
    await addFiles(files);
  }

  async function addFiles(files: File[]) {
    attachError = '';
    for (const file of files) {
      if (attachments.length >= maxImages) {
        attachError = `最多只能附 ${maxImages} 張圖片。`;
        break;
      }
      const mediaType = file.type === 'image/jpg' ? 'image/jpeg' : file.type;
      if (mediaType !== 'image/jpeg' && mediaType !== 'image/png') {
        attachError = '只支援 JPG／PNG 圖片。';
        continue;
      }
      if (file.size > maxImageBytes) {
        attachError = '單張圖片不可超過 5 MB。';
        continue;
      }
      const bytes = new Uint8Array(await file.arrayBuffer());
      const data = bytesToBase64(bytes);
      attachments.push({
        id: nextAttachmentID++,
        name: file.name || '圖片',
        mediaType,
        size: file.size,
        data,
        preview: `data:${mediaType};base64,${data}`
      });
    }
  }

  function bytesToBase64(bytes: Uint8Array): string {
    const chunk = 0x8000;
    let binary = '';
    for (let i = 0; i < bytes.length; i += chunk) {
      binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
    }
    return btoa(binary);
  }

  function removeAttachment(id: number) {
    attachments = attachments.filter((attachment) => attachment.id !== id);
    attachError = '';
  }

  function describeError(code: string, message: string, retryAfter?: number): string {
    switch (code) {
      case 'rate_limited':
        return '請求太頻繁，請稍候再試。';
      case 'quota_exceeded':
        return retryAfter
          ? `今日額度已用完，約 ${Math.ceil(retryAfter / 60)} 分鐘後或明日再試。`
          : '今日額度已用完，請明日再試或登入取得更多額度。';
      case 'busy':
        return '服務忙碌中，請稍後再送出。';
      case 'timeout':
        return '這次查詢逾時了，請再試一次或把問題拆小。';
      case 'login_required':
        return '此功能需要登入後使用。';
      case 'auth_unavailable':
        return '登入狀態暫時無法確認，請重新整理或稍後再試。';
      case 'bad_request':
        return message || '送出的內容不完整，請調整後再試。';
      case 'unsupported_media_type':
        return '伺服器不接受這種圖片格式。';
      case 'payload_too_large':
      case 'request_too_large':
        return '圖片太大，請縮小或減少張數。';
      case 'too_many_images':
        return '最多只能附 2 張圖片。';
      case 'unsupported_image_type':
        return '只支援 JPG／PNG 圖片。';
      case 'image_too_large':
        return '圖片太大（單張上限 5 MB、合計 10 MB）。';
      case 'invalid_image':
        return '圖片格式不正確，請換一張再試。';
      default:
        return message || '發生未預期的錯誤，請稍後再試。';
    }
  }

  async function sendMessage() {
    const text = input.trim();
    if ((!text && attachments.length === 0) || sending || metaState === 'loading') return;
    const outgoingImages: AskImage[] = attachments.map((attachment) => ({
      media_type: attachment.mediaType,
      data: attachment.data
    }));
    const previews = attachments.map((attachment) => attachment.preview);
    input = '';
    attachments = [];
    attachError = '';
    sending = true;
    const userMessage = pushMessage('user', text);
    if (previews.length) userMessage.images = previews;
    const answer = pushMessage('assistant');
    inFlight = new AbortController();

    try {
      const body: Record<string, unknown> = { message: text };
      if (conversationId) body.conversation_id = conversationId;
      if (outgoingImages.length) body.images = outgoingImages;
      const res = await fetch('/api/ask', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
        body: JSON.stringify(body),
        signal: inFlight.signal
      });

      if (!res.ok) {
        const err = (await res.json().catch(() => ({}))) as Partial<AskError>;
        answer.error = describeError(err.code ?? '', err.message ?? '', err.retry_after);
        return;
      }

      const contentType = res.headers.get('content-type') ?? '';
      if (contentType.includes('text/event-stream') && res.body) {
        const completed = await readSSE(res.body, answer);
        if (!completed && !answer.error) {
          answer.error = '連線中斷，沒有收到完整回覆，請重試。';
        }
      } else {
        const done = (await res.json()) as AskDone;
        applyDone(answer, done);
      }
    } catch (error) {
      if (error instanceof DOMException && error.name === 'AbortError') {
        answer.stopped = true;
        if (!answer.text) answer.text = '已停止。';
      } else {
        answer.error = '無法連線到對話服務，請檢查網路後再試。';
      }
    } finally {
      sending = false;
      inFlight = null;
      answer.status = undefined;
      if (!answer.text && !answer.error) answer.text = '（沒有收到回覆）';
      scrollToBottom();
      composer?.focus();
    }
  }

  async function readSSE(body: ReadableStream<Uint8Array>, answer: ChatMessage): Promise<boolean> {
    const reader = body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    let completed = false;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      let boundary = buffer.indexOf('\n\n');
      while (boundary >= 0) {
        const chunk = buffer.slice(0, boundary);
        buffer = buffer.slice(boundary + 2);
        completed = handleEvent(chunk, answer) || completed;
        boundary = buffer.indexOf('\n\n');
      }
    }
    if (buffer.trim()) completed = handleEvent(buffer, answer) || completed;
    return completed;
  }

  function handleEvent(chunk: string, answer: ChatMessage): boolean {
    let event = 'message';
    const dataLines: string[] = [];
    for (const rawLine of chunk.split('\n')) {
      const line = rawLine.endsWith('\r') ? rawLine.slice(0, -1) : rawLine;
      if (!line || line.startsWith(':')) continue;
      if (line.startsWith('event:')) event = line.slice(6).trim();
      else if (line.startsWith('data:')) dataLines.push(line.slice(5).trimStart());
    }
    if (!dataLines.length) return false;
    let data: Record<string, unknown>;
    try {
      data = JSON.parse(dataLines.join('\n')) as Record<string, unknown>;
    } catch {
      return false;
    }
    if (event === 'delta') {
      const t = data.t;
      if (typeof t === 'string' && t) {
        answer.status = undefined;
        answer.text += t;
        scrollToBottom();
      }
      return false;
    }
    if (event === 'status') {
      const t = data.t;
      if (typeof t === 'string' && t) answer.status = t;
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
    }
    return false;
  }

  function applyDone(answer: ChatMessage, done: AskDone) {
    if (done.reply) answer.text = done.reply;
    if (done.conversation_id) rememberConversation(done.conversation_id);
    if (done.requests_left_today !== null) requestsLeft = done.requests_left_today;
    if (meta && done.logged_in !== meta.logged_in) meta.logged_in = done.logged_in;
    scrollToBottom();
  }

  function stopStreaming() {
    inFlight?.abort();
  }

  function startNewConversation() {
    if (sending) return;
    rememberConversation(null);
    messages = [];
    requestsLeft = null;
    composer?.focus();
  }

  function useSuggestion(text: string) {
    input = text;
    composer?.focus();
  }

  async function openTools() {
    tab = 'tools';
    if (toolsState === 'ready' || toolsState === 'loading') return;
    toolsState = 'loading';
    toolsError = '';
    try {
      const res = await fetch('/api/tools', { headers: { Accept: 'application/json' } });
      if (!res.ok) throw new Error(String(res.status));
      const data = (await res.json()) as { tools: ToolInfo[] };
      tools = data.tools ?? [];
      toolsState = 'ready';
      if (tools.length && !selectedTool) selectTool(tools[0]);
    } catch {
      toolsState = 'error';
      toolsError = '工具清單暫時無法載入，請確認服務已啟動後再試。';
    }
  }

  function selectTool(tool: ToolInfo) {
    selectedTool = tool;
    toolArgs = '{}';
    toolOutput = '';
    toolError = '';
  }

  async function runTool() {
    if (!selectedTool || toolRunning) return;
    toolError = '';
    toolOutput = '';
    let parsed: unknown;
    try {
      parsed = JSON.parse(toolArgs || '{}');
    } catch {
      toolError = '參數不是合法的 JSON，請修正後再執行。';
      return;
    }
    if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) {
      toolError = '參數必須是 JSON 物件（例如 {"stage":"立志登塔"}）。';
      return;
    }
    toolRunning = true;
    try {
      const res = await fetch('/api/tool', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        body: JSON.stringify({ name: selectedTool.name, arguments: parsed })
      });
      const data = (await res.json().catch(() => ({}))) as {
        ok?: boolean;
        output?: unknown;
        error?: string;
        code?: string;
        message?: string;
        retry_after?: number;
        requests_left_today?: number;
      };
      if (typeof data.requests_left_today === 'number') requestsLeft = data.requests_left_today;
      if (res.ok && data.ok) {
        toolOutput = typeof data.output === 'string' ? data.output : JSON.stringify(data.output, null, 2);
      } else {
        toolError = describeError(data.code ?? 'internal', data.message ?? data.error ?? '', data.retry_after);
      }
    } catch {
      toolError = '無法連線到工具服務，請稍後再試。';
    } finally {
      toolRunning = false;
    }
  }
</script>

<svelte:head>
  <title>AI 對話｜tos-ai</title>
  <meta
    name="description"
    content="直接用自然語言問神魔之塔攻略：敵技機制、解盾對策、關卡逐波與背包組隊，背後是 tos-ai 的 MCP 工具與每週更新的資料庫。"
  />
</svelte:head>

<main
  id="main"
  class="mx-auto flex min-h-[calc(100dvh-4rem)] w-full max-w-6xl flex-col px-4 pb-10 pt-6 sm:px-6"
>
  <div class="mb-5 flex flex-wrap items-center justify-between gap-3">
    <div class="flex min-w-0 items-center gap-3">
      <BrandMark class="size-9" />
      <div class="min-w-0">
        <h1 class="text-xl font-semibold tracking-tight">神魔 AI 對話</h1>
        <p class="mt-0.5 text-sm text-muted-foreground">
          問敵技、求解盾、看關卡波次，或查你的背包能出什麼隊。
        </p>
      </div>
    </div>
    <div class="flex items-center gap-2">
      {#if meta?.logged_in}
        <a
          href={accountURL}
          class="inline-flex min-h-9 items-center rounded-full border border-border px-3 text-xs font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          @{meta.display_name ?? '已登入'}
        </a>
      {:else}
        <a href={loginURL} class={buttonVariants({ variant: 'outline', size: 'sm', class: 'min-h-9 gap-1.5' })}>
          <LogIn class="size-3.5" aria-hidden="true" />
          登入
        </a>
      {/if}
      <button
        type="button"
        class={buttonVariants({ variant: 'ghost', size: 'sm', class: 'min-h-9 gap-1.5' })}
        onclick={startNewConversation}
        disabled={sending}
      >
        <Plus class="size-4" aria-hidden="true" />
        新對話
      </button>
    </div>
  </div>

  <div
    class="mb-4 inline-flex items-center gap-1 rounded-full border border-border bg-card p-1"
    role="tablist"
    aria-label="對話模式"
  >
    <button
      type="button"
      role="tab"
      id="tab-chat"
      aria-controls="panel-chat"
      aria-selected={tab === 'chat'}
      class="inline-flex min-h-9 items-center gap-1.5 rounded-full px-3.5 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 {tab ===
      'chat'
        ? 'bg-primary text-primary-foreground'
        : 'text-muted-foreground hover:bg-accent hover:text-foreground'}"
      onclick={() => (tab = 'chat')}
    >
      <MessageSquare class="size-4" aria-hidden="true" />
      對話
    </button>
    {#if meta?.logged_in || meta?.allow_anonymous_playground}
      <button
        type="button"
        role="tab"
        id="tab-tools"
        aria-controls="panel-tools"
        aria-selected={tab === 'tools'}
        class="inline-flex min-h-9 items-center gap-1.5 rounded-full px-3.5 text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 {tab ===
        'tools'
          ? 'bg-primary text-primary-foreground'
          : 'text-muted-foreground hover:bg-accent hover:text-foreground'}"
        onclick={openTools}
      >
        <Wrench class="size-4" aria-hidden="true" />
        工具遊樂場
      </button>
    {/if}
  </div>

  {#if metaState === 'offline'}
    <div
      class="mb-4 flex items-start gap-2.5 rounded-[10px] border border-warning/40 bg-warning/10 px-3.5 py-3 text-sm text-foreground"
      role="status"
    >
      <CircleAlert class="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
      <p>
        對話服務尚未連線（<span class="font-mono text-xs">/api/*</span>
        還沒接上）。你仍可以瀏覽介面；服務上線後重新整理即可使用。
      </p>
    </div>
  {/if}

  {#if tab === 'chat'}
    <div
      id="panel-chat"
      role="tabpanel"
      aria-labelledby="tab-chat"
      class="flex min-h-[420px] flex-1 flex-col overflow-hidden rounded-xl border border-border bg-card shadow-sm"
    >
      <div
        class="flex items-center justify-between gap-3 border-b border-border px-4 py-2 text-xs text-muted-foreground"
      >
        <span class="inline-flex items-center gap-1.5">
          <Sparkles class="size-3.5 text-primary-text" aria-hidden="true" />
          {meta?.logged_in ? '會員模式' : '訪客模式'}
          {#if requestsLeft !== null}
            <span aria-hidden="true">·</span>
            <span>今日剩餘 {requestsLeft} 次</span>
          {/if}
        </span>
        {#if conversationId}
          <span class="truncate font-mono text-[0.7rem] opacity-70" title={conversationId}>
            對話 {conversationId.slice(0, 8)}
          </span>
        {/if}
      </div>

      <div
        class="flex-1 overflow-y-auto px-4 py-5 sm:px-5"
        bind:this={scroller}
        role="log"
        aria-live="polite"
        aria-label="對話訊息"
      >
        {#if messages.length === 0}
          <div class="mx-auto flex h-full max-w-lg flex-col items-center justify-center text-center">
            <div class="mb-4 flex size-12 items-center justify-center rounded-xl bg-primary/10">
              <Sparkles class="size-6 text-primary-text" aria-hidden="true" />
            </div>
            <p class="text-base font-semibold">今天想查哪一關？</p>
            <p class="mt-1 max-w-sm text-sm text-muted-foreground">
              描述你的問題就好——AI 會自己挑工具查圖鑑、敵技、解盾與你的背包。
            </p>
            <div class="mt-5 flex w-full flex-col gap-2">
              {#each suggestions as suggestion (suggestion)}
                <button
                  type="button"
                  class="rounded-lg border border-border bg-background px-3.5 py-2.5 text-left text-sm text-foreground transition-colors hover:border-primary/40 hover:bg-accent focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
                  onclick={() => useSuggestion(suggestion)}
                >
                  {suggestion}
                </button>
              {/each}
            </div>
          </div>
        {:else}
          <div class="mx-auto flex max-w-3xl flex-col gap-4">
            {#each messages as message (message.id)}
              {#if message.role === 'user'}
                <div class="flex justify-end">
                  <div
                    class="max-w-[88%] rounded-2xl rounded-br-md bg-primary px-3.5 py-2.5 text-sm leading-relaxed text-primary-foreground"
                  >
                    {#if message.images?.length}
                      <div class="mb-1.5 flex flex-wrap justify-end gap-1.5">
                        {#each message.images as src (src)}
                          <img
                            {src}
                            alt="附圖"
                            class="max-h-44 rounded-lg border border-primary-foreground/25 object-contain"
                          />
                        {/each}
                      </div>
                    {/if}
                    <div class="whitespace-pre-wrap break-words">{message.text}</div>
                  </div>
                </div>
              {:else}
                <div class="flex items-start gap-2.5">
                  <div class="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-lg bg-primary/10">
                    <Sparkles class="size-3.5 text-primary-text" aria-hidden="true" />
                  </div>
                  <div class="min-w-0 max-w-[88%]">
                    <div
                      class="whitespace-pre-wrap break-words rounded-2xl rounded-bl-md border border-border bg-background px-3.5 py-2.5 text-sm leading-relaxed"
                    >
                      {#if message.text}<div class="whitespace-pre-wrap break-words">{message.text}</div>{/if}
                      {#if sending && (message.status || !message.text)}
                        <div
                          class="{message.text ? 'mt-1.5 ' : ''}inline-flex items-center gap-1.5 text-xs text-muted-foreground"
                        >
                          <LoaderCircle class="size-3.5 animate-spin" aria-hidden="true" />
                          {message.status ?? '查詢中…'}
                        </div>
                      {/if}
                    </div>
                    {#if message.stopped}
                      <p class="mt-1 text-xs text-muted-foreground">已停止產生。</p>
                    {/if}
                    {#if message.error}
                      <div
                        class="mt-1.5 flex items-start gap-2 rounded-[10px] border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
                        role="alert"
                      >
                        <CircleAlert class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
                        <span>
                          {message.error}
                          {#if message.error.includes('登入')}
                            <a class="underline underline-offset-2" href={loginURL}>前往登入</a>
                          {/if}
                        </span>
                      </div>
                    {/if}
                  </div>
                </div>
              {/if}
            {/each}
          </div>
        {/if}
      </div>

      <form
        class="border-t border-border bg-card p-3 sm:p-4"
        onsubmit={(event) => {
          event.preventDefault();
          void sendMessage();
        }}
      >
        <div class="mx-auto max-w-3xl">
          {#if attachments.length || attachError}
            <div class="mb-2 flex flex-wrap items-center gap-2">
              {#each attachments as attachment (attachment.id)}
                <div class="relative">
                  <img
                    src={attachment.preview}
                    alt={attachment.name}
                    class="size-14 rounded-lg border border-border object-cover"
                  />
                  <button
                    type="button"
                    class="absolute -right-1.5 -top-1.5 flex size-5 items-center justify-center rounded-full border border-border bg-background text-muted-foreground shadow-sm transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
                    onclick={() => removeAttachment(attachment.id)}
                    aria-label="移除 {attachment.name}"
                  >
                    <X class="size-3" aria-hidden="true" />
                  </button>
                </div>
              {/each}
              {#if attachError}
                <p class="text-xs text-destructive" role="alert">{attachError}</p>
              {/if}
            </div>
          {/if}
          <div
            class="flex items-end gap-2 rounded-xl border border-input bg-background p-1.5 focus-within:border-primary focus-within:ring-3 focus-within:ring-ring/20"
          >
            <button
              type="button"
              class={buttonVariants({
                size: 'icon',
                variant: 'ghost',
                class: 'size-10 rounded-lg text-muted-foreground'
              })}
              onclick={pickImages}
              disabled={sending || metaState === 'offline' || attachments.length >= maxImages}
              aria-label="附加圖片（最多 2 張 JPG／PNG）"
              title="附加圖片（最多 2 張 JPG／PNG）"
            >
              <ImagePlus class="size-4" aria-hidden="true" />
            </button>
            <input
              bind:this={fileInput}
              type="file"
              accept="image/jpeg,image/png,.jpg,.jpeg,.png"
              multiple
              class="sr-only"
              tabindex="-1"
              aria-hidden="true"
              onchange={onFilesSelected}
            />
            <label class="sr-only" for="chat-input">輸入訊息</label>
            <textarea
              id="chat-input"
              bind:this={composer}
              bind:value={input}
              rows="1"
              maxlength={maxChars}
              placeholder={metaState === 'offline' ? '對話服務尚未連線' : '問關卡、敵技、解盾或背包組隊…（可貼上 1–2 張圖片）'}
              class="max-h-40 min-h-10 flex-1 resize-none bg-transparent px-2.5 py-2 text-sm leading-relaxed outline-none placeholder:text-muted-foreground disabled:opacity-60"
              disabled={metaState === 'offline'}
              onpaste={onComposerPaste}
              onkeydown={(event) => {
                if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
                  event.preventDefault();
                  void sendMessage();
                }
              }}
            ></textarea>
            {#if sending}
              <button
                type="button"
                class={buttonVariants({ size: 'icon', variant: 'secondary', class: 'size-10 rounded-lg' })}
                onclick={stopStreaming}
                aria-label="停止產生"
                title="停止產生"
              >
                <Square class="size-4" aria-hidden="true" />
              </button>
            {:else}
              <button
                type="submit"
                class={buttonVariants({ size: 'icon', class: 'size-10 rounded-lg' })}
                disabled={(!input.trim() && attachments.length === 0) || metaState === 'offline'}
                aria-label="送出訊息"
                title="送出訊息"
              >
                <ArrowUp class="size-4" aria-hidden="true" />
              </button>
            {/if}
          </div>
          <div class="mt-1.5 flex items-center justify-between px-1 text-[0.7rem] text-muted-foreground">
            <span>Enter 送出 · Shift+Enter 換行 · 可附 2 張 JPG／PNG（或直接貼上）</span>
            <span class="tabular-nums">{input.length}/{maxChars}</span>
          </div>
        </div>
      </form>
    </div>
  {:else}
    <div
      id="panel-tools"
      role="tabpanel"
      aria-labelledby="tab-tools"
      class="overflow-hidden rounded-xl border border-border bg-card shadow-sm"
    >
      {#if toolsState === 'loading'}
        <div class="flex items-center justify-center gap-2 px-6 py-16 text-sm text-muted-foreground">
          <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />
          載入工具清單…
        </div>
      {:else if toolsState === 'error'}
        <div class="flex flex-col items-center gap-3 px-6 py-16 text-center">
          <CircleAlert class="size-5 text-destructive" aria-hidden="true" />
          <p class="text-sm text-muted-foreground">{toolsError}</p>
          <button
            type="button"
            class={buttonVariants({ variant: 'outline', size: 'sm', class: 'gap-1.5' })}
            onclick={() => {
              toolsState = 'idle';
              void openTools();
            }}
          >
            <RotateCcw class="size-3.5" aria-hidden="true" />
            重試
          </button>
        </div>
      {:else if tools.length === 0}
        <div class="flex flex-col items-center gap-2 px-6 py-16 text-center">
          <Terminal class="size-5 text-muted-foreground" aria-hidden="true" />
          <p class="text-sm text-muted-foreground">目前沒有可用的工具。</p>
        </div>
      {:else}
        <div class="grid md:grid-cols-[280px_minmax(0,1fr)]">
          <div class="border-b border-border md:border-b-0 md:border-r">
            <div
              class="flex items-center justify-between border-b border-border px-3.5 py-2.5 text-xs text-muted-foreground"
            >
              <span>工具（{tools.length}）</span>
              <span class="inline-flex items-center gap-1">
                <Terminal class="size-3.5" aria-hidden="true" />
                直接呼叫
              </span>
            </div>
            <ul class="max-h-[300px] overflow-y-auto p-1.5 md:max-h-[560px]" aria-label="可用工具">
              {#each tools as tool (tool.name)}
                <li>
                  <button
                    type="button"
                    class="w-full rounded-md px-2.5 py-2 text-left transition-colors focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 {selectedTool?.name ===
                    tool.name
                      ? 'bg-primary/10 text-foreground'
                      : 'text-muted-foreground hover:bg-accent hover:text-foreground'}"
                    aria-pressed={selectedTool?.name === tool.name}
                    onclick={() => selectTool(tool)}
                  >
                    <span class="flex items-center justify-between gap-2">
                      <span class="truncate font-mono text-xs font-medium">{tool.name}</span>
                      <span
                        class="shrink-0 rounded-full border border-border px-1.5 py-0.5 text-[0.65rem] {tool.read_only
                          ? 'text-emerald-600 dark:text-emerald-400'
                          : 'text-amber-600 dark:text-amber-400'}"
                      >
                        {tool.read_only ? '唯讀' : '寫入'}
                      </span>
                    </span>
                    <span class="mt-0.5 line-clamp-2 block text-xs leading-snug opacity-80"
                      >{tool.description}</span
                    >
                  </button>
                </li>
              {/each}
            </ul>
          </div>

          <div class="min-w-0 p-4 sm:p-5">
            {#if selectedTool}
              <div class="flex flex-wrap items-start justify-between gap-2">
                <div class="min-w-0">
                  <h2 class="truncate font-mono text-sm font-semibold">{selectedTool.name}</h2>
                  <p class="mt-1 text-sm text-muted-foreground">{selectedTool.description}</p>
                </div>
                <span class="rounded-full border border-border px-2 py-0.5 text-xs text-muted-foreground">
                  {selectedTool.read_only ? '唯讀' : '會寫入資料'}
                </span>
              </div>

              <details class="mt-4 rounded-lg border border-border bg-background">
                <summary
                  class="cursor-pointer rounded-lg px-3 py-2 text-xs font-medium text-muted-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
                >
                  參數結構（JSON Schema）
                </summary>
                <pre class="max-h-64 overflow-auto border-t border-border px-3 py-2.5 text-xs leading-relaxed">
{JSON.stringify(selectedTool.parameters ?? {}, null, 2)}</pre>
              </details>

              <div class="mt-4">
                <label for="tool-args" class="mb-1.5 block text-xs font-medium text-muted-foreground">
                  參數（JSON 物件）
                </label>
                <textarea
                  id="tool-args"
                  bind:value={toolArgs}
                  rows="5"
                  spellcheck="false"
                  class="w-full resize-y rounded-lg border border-input bg-background px-3 py-2 font-mono text-xs leading-relaxed outline-none focus:border-primary focus:ring-3 focus:ring-ring/20"
                ></textarea>
              </div>

              <div class="mt-3 flex items-center gap-2">
                <button
                  type="button"
                  class={buttonVariants({ size: 'sm', class: 'gap-1.5' })}
                  onclick={runTool}
                  disabled={toolRunning}
                >
                  {#if toolRunning}
                    <LoaderCircle class="size-3.5 animate-spin" aria-hidden="true" />
                    執行中…
                  {:else}
                    <Terminal class="size-3.5" aria-hidden="true" />
                    執行工具
                  {/if}
                </button>
                {#if requestsLeft !== null}
                  <span class="text-xs text-muted-foreground">今日剩餘 {requestsLeft} 次</span>
                {/if}
              </div>

              {#if toolError}
                <div
                  class="mt-3 flex items-start gap-2 rounded-[10px] border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
                  role="alert"
                >
                  <CircleAlert class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
                  {toolError}
                </div>
              {/if}

              {#if toolOutput}
                <div class="mt-4">
                  <p class="mb-1.5 text-xs font-medium text-muted-foreground">輸出</p>
                  <pre
                    class="max-h-80 overflow-auto whitespace-pre-wrap break-words rounded-lg border border-border bg-background px-3 py-2.5 font-mono text-xs leading-relaxed">{toolOutput}</pre
                  >
                </div>
              {/if}
            {:else}
              <p class="text-sm text-muted-foreground">從左側選一個工具開始。</p>
            {/if}
          </div>
        </div>
      {/if}
    </div>
  {/if}

  <p class="mt-4 text-center text-xs text-muted-foreground">
    回覆由 AI 依 tos-ai 資料庫與 MCP 工具產生，重要判斷請自行复核。
  </p>
</main>
