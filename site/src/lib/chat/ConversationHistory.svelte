<script lang="ts">
  import Archive from 'lucide-svelte/icons/archive';
  import ArchiveRestore from 'lucide-svelte/icons/archive-restore';
  import CircleAlert from 'lucide-svelte/icons/circle-alert';
  import History from 'lucide-svelte/icons/history';
  import LoaderCircle from 'lucide-svelte/icons/loader-circle';
  import MessageSquare from 'lucide-svelte/icons/message-square';
  import Plus from 'lucide-svelte/icons/plus';
  import RotateCcw from 'lucide-svelte/icons/rotate-ccw';
  import Trash2 from 'lucide-svelte/icons/trash-2';
  import X from 'lucide-svelte/icons/x';
  import { formatRelativeDate } from './history.js';
  import './chat-scroll.css';
  import type { ConversationSummary } from './types.js';

  let {
    conversations,
    state: listState,
    error,
    activeId,
    loadingConversationId,
    mobile = false,
    tab = 'active',
    archivedCount = 0,
    mutatingId = '',
    actionError = '',
    onDismissActionError,
    onTabChange,
    onSelect,
    onRetry,
    onNewConversation,
    onArchive,
    onDelete,
    onClose
  }: {
    conversations: ConversationSummary[];
    state: 'idle' | 'loading' | 'ready' | 'error';
    error: string;
    activeId: string;
    loadingConversationId: string;
    mobile?: boolean;
    tab?: 'active' | 'archived';
    archivedCount?: number;
    mutatingId?: string;
    actionError?: string;
    onDismissActionError?: () => void;
    onTabChange?: (tab: 'active' | 'archived') => void;
    onSelect: (id: string) => void;
    onRetry: () => void;
    onNewConversation: () => void;
    onArchive?: (id: string, archived: boolean) => void;
    onDelete?: (id: string) => void;
    onClose?: () => void;
  } = $props();

  let confirmingDeleteId = $state('');

  function switchTab(next: 'active' | 'archived') {
    confirmingDeleteId = '';
    onTabChange?.(next);
  }
</script>

<div class="flex h-full min-h-0 flex-col">
  <!-- Panel Header -->
  <div class="flex shrink-0 items-center justify-between gap-2 border-b border-border/80 px-3.5 py-2.5">
    <div class="flex min-w-0 items-center gap-2">
      <History class="size-4 shrink-0 text-[var(--primary-text)]" />
      <h2 class="truncate text-xs font-semibold tracking-wide text-foreground">歷史對話</h2>
      {#if listState === 'ready'}
        <span class="rounded-full border border-border bg-muted/65 px-1.5 py-0.5 text-[10px] tabular-nums text-muted-foreground">
          {conversations.length}
        </span>
      {/if}
    </div>

    <div class="flex shrink-0 items-center gap-1">
      <button
        type="button"
        onclick={onRetry}
        disabled={listState === 'loading'}
        aria-label="重新整理歷史對話"
        title="重新整理歷史對話"
        class="inline-flex size-9 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-45"
      >
        <RotateCcw class="size-3.5 {listState === 'loading' ? 'motion-safe:animate-spin' : ''}" />
      </button>

      {#if mobile && onClose}
        <button
          type="button"
          onclick={onClose}
          aria-label="關閉歷史對話"
          class="inline-flex size-10 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <X class="size-4" />
        </button>
      {/if}
    </div>
  </div>

  <!-- Quick New Conversation + Tab Switcher -->
  <div class="shrink-0 space-y-2 border-b border-border/60 p-2.5">
    <button
      type="button"
      onclick={onNewConversation}
      class="flex min-h-11 w-full items-center justify-center gap-2 rounded-xl border border-border bg-background/75 px-3 text-xs font-medium text-foreground transition-colors hover:border-primary/45 hover:bg-accent/65 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <Plus class="size-3.5 shrink-0 text-[var(--primary-text)]" />
      <span>開啟新對話</span>
    </button>

    {#if onTabChange}
      <div
        role="tablist"
        aria-label="歷史對話分類"
        class="grid grid-cols-2 gap-1 rounded-xl border border-border/80 bg-muted/45 p-0.5"
      >
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'active'}
          onclick={() => switchTab('active')}
          class="inline-flex min-h-9 items-center justify-center gap-1 rounded-[10px] px-2 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring {tab === 'active'
            ? 'bg-card text-foreground shadow-xs'
            : 'text-muted-foreground hover:text-foreground'}"
        >
          <span>使用中</span>
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'archived'}
          onclick={() => switchTab('archived')}
          class="inline-flex min-h-9 items-center justify-center gap-1.5 rounded-[10px] px-2 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring {tab === 'archived'
            ? 'bg-card text-foreground shadow-xs'
            : 'text-muted-foreground hover:text-foreground'}"
        >
          <span>已封存</span>
          {#if archivedCount > 0}
            <span class="rounded-full border border-border bg-muted/70 px-1.5 py-0 text-[10px] tabular-nums text-muted-foreground">
              {archivedCount}
            </span>
          {/if}
        </button>
      </div>
    {/if}
  </div>

  {#if actionError}
    <div
      role="alert"
      class="mx-2 mt-2 flex shrink-0 items-center justify-between gap-2 rounded-xl border border-destructive/35 bg-destructive/10 px-2.5 py-2 text-xs text-destructive"
    >
      <span class="min-w-0 flex-1">{actionError}</span>
      {#if onDismissActionError}
        <button
          type="button"
          onclick={onDismissActionError}
          aria-label="關閉錯誤訊息"
          class="inline-flex size-8 shrink-0 items-center justify-center rounded-lg hover:bg-destructive/15 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <X class="size-3.5" />
        </button>
      {/if}
    </div>
  {/if}

  <!-- Scrollable Navigation List -->
  <nav
    id={mobile ? undefined : 'chat-history-nav'}
    aria-label="歷史對話列表"
    class="chat-scroll min-h-0 flex-1 overflow-y-auto p-2"
  >
    {#if listState === 'loading' || listState === 'idle'}
      <div class="space-y-1.5" aria-busy="true" aria-label="載入歷史對話">
        {#each [1, 2, 3, 4, 5] as row (row)}
          <div class="rounded-xl border border-border/60 bg-muted/35 p-3">
            <div class="h-3.5 w-4/5 rounded bg-muted/80 motion-safe:animate-pulse"></div>
            <div class="mt-2 h-2.5 w-1/3 rounded bg-muted/60 motion-safe:animate-pulse"></div>
          </div>
        {/each}
      </div>
    {:else if listState === 'error'}
      <div
        role="alert"
        class="m-1 flex flex-col items-start gap-2.5 rounded-xl border border-destructive/35 bg-destructive/10 p-3.5 text-xs text-destructive"
      >
        <div class="flex items-start gap-2">
          <CircleAlert class="mt-0.5 size-4 shrink-0" />
          <span>{error || '目前無法載入歷史對話清單。'}</span>
        </div>
        <button
          type="button"
          onclick={onRetry}
          class="inline-flex min-h-10 items-center gap-1.5 rounded-lg border border-destructive/40 bg-background/85 px-3 text-xs font-medium text-destructive transition-colors hover:bg-destructive hover:text-destructive-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <RotateCcw class="size-3.5" />
          <span>重試</span>
        </button>
      </div>
    {:else if conversations.length === 0}
      <div class="flex flex-col items-center justify-center px-3 py-10 text-center">
        <div class="mb-2.5 flex size-10 items-center justify-center rounded-xl border border-border bg-muted/40 text-muted-foreground">
          {#if tab === 'archived'}
            <Archive class="size-4" />
          {:else}
            <MessageSquare class="size-4" />
          {/if}
        </div>
        <p class="text-xs font-medium text-foreground">
          {tab === 'archived' ? '目前沒有已封存的對話' : '還沒有對話紀錄'}
        </p>
        <p class="mt-1 text-[11px] leading-relaxed text-muted-foreground">
          {tab === 'archived'
            ? '暫時不需置頂顯示的對話可點選封存收納，隨時能取消封存。'
            : '開始提問並取得回覆後，對話會自動保存於此。'}
        </p>
      </div>
    {:else}
      <ul class="space-y-1">
        {#each conversations as item (item.id)}
          {@const isActive = activeId === item.id}
          {@const isLoadingItem = loadingConversationId === item.id}
          {@const isMutating = mutatingId === item.id}
          {@const isConfirming = confirmingDeleteId === item.id}
          {@const relTime = formatRelativeDate((tab === 'archived' ? item.archived_at : '') || item.updated_at || item.created_at)}
          <li
            class="group/conv rounded-xl border transition-colors {isConfirming
              ? 'border-destructive/35 bg-destructive/10 p-2'
              : isActive
                ? 'border-primary/45 bg-primary/10 text-foreground dark:border-indigo-400/35 dark:bg-indigo-500/15'
                : 'border-transparent text-muted-foreground hover:border-border/80 hover:bg-accent/55 hover:text-foreground'}"
          >
            {#if isConfirming}
              <div class="flex flex-col gap-2">
                <p class="truncate px-1 text-xs font-medium text-destructive">
                  確定永久刪除「{item.title}」？
                </p>
                <div class="flex items-center justify-end gap-1.5">
                  <button
                    type="button"
                    disabled={isMutating}
                    onclick={() => (confirmingDeleteId = '')}
                    class="inline-flex min-h-10 items-center rounded-lg border border-border bg-background px-2.5 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50 sm:min-h-8"
                  >
                    取消
                  </button>
                  <button
                    type="button"
                    disabled={isMutating}
                    onclick={() => {
                      confirmingDeleteId = '';
                      onDelete?.(item.id);
                    }}
                    class="inline-flex min-h-10 items-center gap-1 rounded-lg bg-destructive px-2.5 text-xs font-medium text-destructive-foreground transition-colors hover:brightness-110 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50 sm:min-h-8"
                  >
                    <Trash2 class="size-3.5 shrink-0" />
                    <span>確認刪除</span>
                  </button>
                </div>
              </div>
            {:else}
              <div class="flex items-center gap-0.5 pr-1">
                <button
                  type="button"
                  disabled={isMutating}
                  onclick={() => onSelect(item.id)}
                  title={item.title}
                  aria-current={isActive ? 'page' : undefined}
                  class="flex min-h-12 min-w-0 flex-1 flex-col items-start justify-center gap-0.5 rounded-xl px-2.5 py-2 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-60"
                >
                  <div class="flex w-full items-center justify-between gap-2">
                    <span class="min-w-0 flex-1 truncate text-[13px] font-medium text-foreground">
                      {item.title}
                    </span>
                    {#if isLoadingItem || isMutating}
                      <LoaderCircle class="size-3.5 shrink-0 text-[var(--primary-text)] motion-safe:animate-spin" />
                    {/if}
                  </div>
                  {#if relTime}
                    <span class="text-[11px] tabular-nums text-muted-foreground">
                      {relTime}
                    </span>
                  {/if}
                </button>

                {#if onArchive || onDelete}
                  <div
                    class="flex shrink-0 items-center gap-0.5 transition-opacity {isActive || tab === 'archived'
                      ? 'opacity-100'
                      : 'opacity-80 sm:opacity-0 sm:group-hover/conv:opacity-100 sm:group-focus-within/conv:opacity-100'}"
                  >
                    {#if onArchive}
                      <button
                        type="button"
                        disabled={isMutating}
                        onclick={(e) => {
                          e.stopPropagation();
                          confirmingDeleteId = '';
                          onArchive(item.id, tab !== 'archived');
                        }}
                        aria-label={tab === 'archived' ? `取消封存「${item.title}」` : `封存「${item.title}」`}
                        title={tab === 'archived' ? '取消封存' : '封存'}
                        class="inline-flex size-11 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-background/80 hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-40 sm:size-8"
                      >
                        {#if tab === 'archived'}
                          <ArchiveRestore class="size-3.5" />
                        {:else}
                          <Archive class="size-3.5" />
                        {/if}
                      </button>
                    {/if}
                    {#if onDelete}
                      <button
                        type="button"
                        disabled={isMutating}
                        onclick={(e) => {
                          e.stopPropagation();
                          confirmingDeleteId = item.id;
                        }}
                        aria-label={`刪除「${item.title}」`}
                        title="刪除對話"
                        class="inline-flex size-11 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-destructive/15 hover:text-destructive focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-40 sm:size-8"
                      >
                        <Trash2 class="size-3.5" />
                      </button>
                    {/if}
                  </div>
                {/if}
              </div>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  </nav>
</div>
