<script lang="ts">
  import Check from 'lucide-svelte/icons/check';
  import ChevronDown from 'lucide-svelte/icons/chevron-down';
  import CircleAlert from 'lucide-svelte/icons/circle-alert';
  import Copy from 'lucide-svelte/icons/copy';
  import LoaderCircle from 'lucide-svelte/icons/loader-circle';
  import Play from 'lucide-svelte/icons/play';
  import RotateCcw from 'lucide-svelte/icons/rotate-ccw';
  import Search from 'lucide-svelte/icons/search';
  import Terminal from 'lucide-svelte/icons/terminal';
  import X from 'lucide-svelte/icons/x';
  import { buttonVariants } from '#lib/components/ui/button/index.js';
  import { buildArgsTemplate } from './markdown.js';
  import type { ToolInfo } from './types.js';

  let {
    tools,
    toolsState,
    toolsError,
    selectedTool,
    toolArgs = $bindable('{}'),
    toolOutput,
    toolError,
    toolRunning,
    requestsLeft,
    onRetryLoad,
    onSelectTool,
    onRunTool
  }: {
    tools: ToolInfo[];
    toolsState: 'idle' | 'loading' | 'ready' | 'error';
    toolsError: string;
    selectedTool: ToolInfo | null;
    toolArgs: string;
    toolOutput: string;
    toolError: string;
    toolRunning: boolean;
    requestsLeft: number | null;
    onRetryLoad: () => void;
    onSelectTool: (tool: ToolInfo) => void;
    onRunTool: () => void;
  } = $props();

  let search = $state('');
  let outputCopied = $state(false);
  let copyTimer: ReturnType<typeof setTimeout> | undefined;

  const filteredTools = $derived.by(() => {
    const q = search.trim().toLowerCase();
    if (!q) return tools;
    return tools.filter(
      (tool) =>
        tool.name.toLowerCase().includes(q) || tool.description.toLowerCase().includes(q)
    );
  });

  const hasSchemaProps = $derived.by(() => {
    if (!selectedTool?.parameters || typeof selectedTool.parameters !== 'object') return false;
    const props = (selectedTool.parameters as { properties?: Record<string, unknown> }).properties;
    return Boolean(props && Object.keys(props).length > 0);
  });

  async function copyOutput() {
    if (!toolOutput) return;
    try {
      await navigator.clipboard.writeText(toolOutput);
      outputCopied = true;
      clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        outputCopied = false;
      }, 1800);
    } catch {
      // Clipboard unavailable; output remains selectable.
    }
  }

  function applySchemaTemplate() {
    if (!selectedTool) return;
    toolArgs = buildArgsTemplate(selectedTool.parameters);
  }
</script>

<div
  id="panel-tools"
  role="tabpanel"
  aria-labelledby="tab-tools"
  class="flex flex-1 flex-col overflow-hidden rounded-2xl border border-border bg-card shadow-sm shadow-zinc-950/[0.04] dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.04)]"
>
  {#if toolsState === 'loading'}
    <div class="grid flex-1 md:grid-cols-[300px_minmax(0,1fr)]" aria-busy="true" aria-label="載入工具清單">
      <div class="border-b border-border p-3 md:border-b-0 md:border-r">
        <div class="h-10 rounded-lg bg-muted/60 animate-pulse"></div>
        <div class="mt-3 space-y-2">
          {#each [1, 2, 3, 4, 5] as row (row)}
            <div class="h-14 rounded-lg bg-muted/40 animate-pulse"></div>
          {/each}
        </div>
      </div>
      <div class="space-y-4 p-5">
        <div class="h-6 w-48 rounded bg-muted/60 animate-pulse"></div>
        <div class="h-4 w-full max-w-md rounded bg-muted/40 animate-pulse"></div>
        <div class="h-32 rounded-xl bg-muted/30 animate-pulse"></div>
      </div>
    </div>
  {:else if toolsState === 'error'}
    <div class="flex flex-1 flex-col items-center justify-center gap-3 px-6 py-16 text-center">
      <div class="flex size-11 items-center justify-center rounded-xl border border-destructive/30 bg-destructive/10 text-destructive">
        <CircleAlert class="size-5" aria-hidden="true" />
      </div>
      <div class="max-w-sm">
        <p class="text-sm font-medium text-foreground">無法載入工具清單</p>
        <p class="mt-1 text-sm text-muted-foreground">{toolsError}</p>
      </div>
      <button
        type="button"
        class={buttonVariants({ variant: 'outline', size: 'default', class: 'min-h-11 gap-1.5 px-4' })}
        onclick={onRetryLoad}
      >
        <RotateCcw class="size-4" aria-hidden="true" />
        重試
      </button>
    </div>
  {:else if tools.length === 0}
    <div class="flex flex-1 flex-col items-center justify-center gap-2 px-6 py-16 text-center">
      <Terminal class="size-5 text-muted-foreground" aria-hidden="true" />
      <p class="text-sm text-muted-foreground">目前沒有可用的工具。</p>
    </div>
  {:else}
    <div class="grid min-h-0 flex-1 md:grid-cols-[300px_minmax(0,1fr)]">
      <div class="flex min-h-0 flex-col border-b border-border bg-background/40 dark:bg-[#121215]/70 md:border-b-0 md:border-r">
        <div class="flex items-center justify-between gap-2 border-b border-border px-3.5 py-2.5 text-xs text-muted-foreground">
          <span class="font-medium text-foreground tabular-nums">
            工具清單（{filteredTools.length}/{tools.length}）
          </span>
          <span class="inline-flex items-center gap-1 font-mono text-[11px]">
            <Terminal class="size-3.5" aria-hidden="true" />
            直接呼叫
          </span>
        </div>

        <div class="border-b border-border/80 p-2.5">
          <label class="sr-only" for="tool-filter">搜尋工具</label>
          <div class="relative flex items-center">
            <Search
              class="pointer-events-none absolute left-3 size-3.5 text-muted-foreground"
              aria-hidden="true"
            />
            <input
              id="tool-filter"
              type="search"
              bind:value={search}
              placeholder="搜尋工具名稱或說明…"
              class="min-h-11 w-full rounded-lg border border-input bg-background pl-8 pr-9 text-xs text-foreground placeholder:text-muted-foreground outline-none transition-colors focus:border-primary focus:ring-[3px] focus:ring-ring/20 md:min-h-9"
            />
            {#if search}
              <button
                type="button"
                onclick={() => (search = '')}
                aria-label="清除搜尋"
                class="absolute right-1 inline-flex size-9 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 md:size-7"
              >
                <X class="size-3.5" aria-hidden="true" />
              </button>
            {/if}
          </div>
        </div>

        <ul
          class="max-h-[240px] flex-1 space-y-1 overflow-y-auto p-2 md:max-h-none"
          aria-label="可用工具"
        >
          {#if filteredTools.length === 0}
            <li class="px-3 py-6 text-center text-xs text-muted-foreground">
              找不到符合「{search}」的工具。
            </li>
          {:else}
            {#each filteredTools as tool (tool.name)}
              {@const active = selectedTool?.name === tool.name}
              <li>
                <button
                  type="button"
                  class="flex min-h-11 w-full flex-col rounded-lg border px-3 py-2 text-left transition-colors focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 {active
                    ? 'border-primary/40 bg-primary/10 text-foreground'
                    : 'border-transparent text-muted-foreground hover:border-border/70 hover:bg-accent/70 hover:text-foreground'}"
                  aria-pressed={active}
                  onclick={() => onSelectTool(tool)}
                >
                  <span class="flex w-full items-center justify-between gap-2">
                    <span class="truncate font-mono text-xs font-medium {active ? 'text-primary-text' : 'text-foreground'}">
                      {tool.name}
                    </span>
                    <span
                      class="shrink-0 rounded-full border px-1.5 py-0.5 text-[10px] font-medium {tool.read_only
                        ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
                        : 'border-amber-500/30 bg-amber-500/10 text-amber-800 dark:text-amber-300'}"
                    >
                      {tool.read_only ? '唯讀' : '寫入'}
                    </span>
                  </span>
                  <span class="mt-1 line-clamp-2 block text-xs leading-snug text-muted-foreground">
                    {tool.description}
                  </span>
                </button>
              </li>
            {/each}
          {/if}
        </ul>
      </div>

      <div class="min-w-0 overflow-y-auto p-4 sm:p-5">
        {#if selectedTool}
          <div class="flex flex-wrap items-start justify-between gap-3 border-b border-border/80 pb-4">
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-2">
                <h2 class="truncate font-mono text-base font-semibold tracking-tight text-foreground">
                  {selectedTool.name}
                </h2>
                <span
                  class="rounded-full border px-2 py-0.5 text-[11px] font-medium {selectedTool.read_only
                    ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
                    : 'border-amber-500/30 bg-amber-500/10 text-amber-800 dark:text-amber-300'}"
                >
                  {selectedTool.read_only ? '唯讀工具' : '會寫入資料'}
                </span>
              </div>
              <p class="mt-1.5 max-w-[68ch] text-sm leading-relaxed text-muted-foreground">
                {selectedTool.description}
              </p>
            </div>
          </div>

          <details class="group mt-4 rounded-xl border border-border bg-background/70 dark:bg-[#121215]">
            <summary
              class="flex min-h-11 cursor-pointer list-none items-center justify-between gap-2 rounded-xl px-3.5 py-2 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
            >
              <span>參數結構（JSON Schema）</span>
              <ChevronDown
                class="size-4 shrink-0 transition-transform duration-150 group-open:rotate-180"
                aria-hidden="true"
              />
            </summary>
            <pre
              class="max-h-60 overflow-auto border-t border-border/80 px-3.5 py-3 font-mono text-xs leading-relaxed text-foreground/90">{JSON.stringify(
                selectedTool.parameters ?? {},
                null,
                2
              )}</pre>
          </details>

          <div class="mt-4">
            <div class="mb-1.5 flex flex-wrap items-center justify-between gap-2">
              <label for="tool-args" class="text-xs font-medium text-muted-foreground">
                參數（JSON 物件）
              </label>
              <div class="flex items-center gap-1.5">
                {#if hasSchemaProps}
                  <button
                    type="button"
                    onclick={applySchemaTemplate}
                    class="inline-flex min-h-11 items-center rounded-md border border-border bg-background px-2.5 text-xs font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 md:min-h-8"
                  >
                    依 Schema 帶入範本
                  </button>
                {/if}
                {#if toolArgs.trim() !== '{}'}
                  <button
                    type="button"
                    onclick={() => (toolArgs = '{}')}
                    class="inline-flex min-h-11 items-center rounded-md px-2 text-xs text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 md:min-h-8"
                  >
                    重設
                  </button>
                {/if}
              </div>
            </div>
            <textarea
              id="tool-args"
              bind:value={toolArgs}
              rows="5"
              spellcheck="false"
              class="w-full resize-y rounded-xl border border-input bg-background px-3.5 py-2.5 font-mono text-xs leading-relaxed text-foreground outline-none transition-colors focus:border-primary focus:ring-[3px] focus:ring-ring/20"
            ></textarea>
          </div>

          <div class="mt-3 flex flex-wrap items-center gap-3">
            <button
              type="button"
              class={buttonVariants({ size: 'default', class: 'min-h-11 gap-2 px-4' })}
              onclick={onRunTool}
              disabled={toolRunning}
            >
              {#if toolRunning}
                <LoaderCircle class="size-4 animate-spin" aria-hidden="true" />
                執行中…
              {:else}
                <Play class="size-3.5" aria-hidden="true" />
                執行工具
              {/if}
            </button>
            {#if requestsLeft !== null}
              <span class="font-mono text-xs text-muted-foreground tabular-nums">
                今日剩餘 {requestsLeft} 次
              </span>
            {/if}
          </div>

          {#if toolError}
            <div
              class="mt-4 flex items-start gap-2.5 rounded-xl border border-destructive/40 bg-destructive/10 px-3.5 py-2.5 text-xs text-destructive"
              role="alert"
            >
              <CircleAlert class="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <span class="leading-relaxed">{toolError}</span>
            </div>
          {/if}

          {#if toolOutput}
            <div class="mt-4 overflow-hidden rounded-xl border border-border bg-background/80 dark:bg-[#121215]">
              <div class="flex items-center justify-between border-b border-border/80 px-3.5 py-2 text-xs text-muted-foreground">
                <span class="font-medium text-foreground">執行結果</span>
                <button
                  type="button"
                  onclick={copyOutput}
                  class="inline-flex min-h-11 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 md:min-h-8"
                >
                  {#if outputCopied}
                    <Check class="size-3.5 text-emerald-500" aria-hidden="true" />
                    <span class="text-emerald-600 dark:text-emerald-400">已複製</span>
                  {:else}
                    <Copy class="size-3.5" aria-hidden="true" />
                    <span>複製結果</span>
                  {/if}
                </button>
              </div>
              <pre
                class="max-h-80 overflow-auto whitespace-pre-wrap break-words px-3.5 py-3 font-mono text-xs leading-relaxed text-foreground">{toolOutput}</pre>
            </div>
          {/if}
        {:else}
          <div class="flex h-full min-h-[240px] items-center justify-center text-sm text-muted-foreground">
            從左側選一個工具開始。
          </div>
        {/if}
      </div>
    </div>
  {/if}
</div>
