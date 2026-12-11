<script lang="ts">
  import Blocks from 'lucide-svelte/icons/blocks';
  import Check from 'lucide-svelte/icons/check';
  import ChevronDown from 'lucide-svelte/icons/chevron-down';
  import ChevronRight from 'lucide-svelte/icons/chevron-right';
  import Database from 'lucide-svelte/icons/database';
  import GitMerge from 'lucide-svelte/icons/git-merge';
  import Sparkles from 'lucide-svelte/icons/sparkles';
  import { Badge } from '#lib/components/ui/badge/index.js';
  import { Card } from '#lib/components/ui/card/index.js';
  import { features, featuresFor } from '#lib/content.js';
  import { live } from '#lib/live.svelte.js';

  const items = $derived(live.stats ? featuresFor(live.stats) : features);

  const icons = {
    sparkles: Sparkles,
    blocks: Blocks,
    database: Database,
    merge: GitMerge
  } as const;
</script>

<section id="features">
  <div class="mx-auto max-w-6xl px-4 py-12 sm:px-6 md:py-16">
    <div class="max-w-2xl">
      <h2 class="text-balance text-3xl font-bold tracking-tight md:text-4xl">
        聊天窗口背後，是四項扎實能力。
      </h2>
      <p class="mt-3 max-w-prose text-sm leading-relaxed text-muted-foreground sm:text-base">
        每個回答都從每週更新的攻略資料庫查出來：卡片、技能、敵技與社群排行，查證、組隊、生圖一次完成；整套工具開源，想自己跑也沒問題。
      </p>
    </div>

    <div class="mt-8 grid grid-cols-1 gap-4 md:mt-10 md:grid-cols-2">
      {#each items as feature (feature.id)}
        {@const Icon = icons[feature.icon]}
        <Card
          as="article"
          class="flex flex-col p-6 transition-colors duration-200 hover:border-zinc-300 dark:hover:border-zinc-700 md:p-7"
        >
          <div class="flex items-center gap-2.5">
            <Icon class="size-5 shrink-0 text-primary-text" aria-hidden="true" />
            <h3 class="text-base font-semibold tracking-tight">{feature.title}</h3>
          </div>

          <p class="mt-3 max-w-prose text-sm leading-relaxed text-muted-foreground">
            {feature.description}
          </p>

          <div class="mt-5 border-t border-border/70 pt-5 @container">
            {#if feature.visual === 'chat'}
              <div>
                <p class="flex items-start gap-2 text-sm leading-relaxed">
                  <span
                    class="inline-flex shrink-0 items-center gap-0.5 pt-0.5 font-mono text-xs text-muted-foreground"
                  >
                    <span>你</span>
                    <ChevronRight class="size-3.5" aria-hidden="true" />
                  </span>
                  <span>{feature.prompt}</span>
                </p>
                <div class="mt-3.5 flex flex-wrap items-center gap-1.5">
                  {#each feature.chips as chip (chip)}
                    <code
                      class="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-foreground/90"
                    >
                      {chip}
                    </code>
                  {/each}
                  <Badge variant="primary" class="font-mono text-[11px]">
                    {feature.result}
                  </Badge>
                </div>
                <p class="mt-3.5 text-sm leading-relaxed text-muted-foreground">
                  {feature.answer}
                </p>
              </div>
            {:else if feature.visual === 'tools'}
              <div>
                <dl class="divide-y divide-border/60 font-mono text-xs tabular-nums">
                  {#each feature.groups as group (group.label)}
                    <div class="flex items-center justify-between gap-3 py-2 first:pt-0 last:pb-0">
                      <dt class="flex shrink-0 items-center gap-2 whitespace-nowrap font-sans text-muted-foreground">
                        <span>{group.label}</span>
                        <span class="font-mono text-[11px] text-foreground/80">
                          ({group.count})
                        </span>
                      </dt>
                      <dd class="truncate text-right font-medium text-foreground">
                        {group.tools[0]} 等
                      </dd>
                    </div>
                  {/each}
                </dl>

                <details class="group mt-3 border-t border-border/60 pt-2">
                  <summary
                    class="flex min-h-11 cursor-pointer list-none items-center justify-between gap-2 rounded-md px-1 text-xs font-medium text-primary-text outline-none hover:text-primary-text/80 focus-visible:ring-[3px] focus-visible:ring-ring/50"
                  >
                    <span>展開全部 22 個 MCP 工具名稱</span>
                    <ChevronDown
                      class="size-4 shrink-0 transition-transform duration-200 group-open:rotate-180"
                      aria-hidden="true"
                    />
                  </summary>
                  <div class="mt-2 space-y-2 pb-1 text-xs">
                    {#each feature.groups as group (group.label)}
                      <div>
                        <p class="text-[11px] font-medium text-muted-foreground">
                          {group.label}（{group.count}）
                        </p>
                        <div class="mt-1 flex flex-wrap gap-1.5">
                          {#each group.tools as toolName (toolName)}
                            <code
                              class="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-foreground/90"
                            >
                              {toolName}
                            </code>
                          {/each}
                        </div>
                      </div>
                    {/each}
                  </div>
                </details>
              </div>
            {:else if feature.visual === 'stats'}
              <dl class="divide-y divide-border/60 font-mono text-xs tabular-nums">
                {#each feature.rows as row (row.label)}
                  <div class="flex items-center justify-between gap-3 py-2.5 first:pt-0 last:pb-0">
                    <dt class="font-sans text-muted-foreground">{row.label}</dt>
                    <dd class="font-medium text-foreground">{row.value}</dd>
                  </div>
                {/each}
              </dl>
            {:else}
              <div class="space-y-2.5 text-xs">
                <div class="flex flex-wrap items-center justify-between gap-2 pb-1">
                  <span class="font-medium text-foreground">{feature.confirmedLabel}</span>
                  <Badge variant="primary" class="gap-1 font-mono text-[11px]">
                    <Check class="size-3" aria-hidden="true" />
                    <span>{feature.confirmedValue}</span>
                  </Badge>
                </div>
                <dl class="divide-y divide-border/60">
                  {#each feature.rows as row (row.label)}
                    <div
                      class="flex flex-col gap-0.5 py-2 first:pt-0 last:pb-0 sm:flex-row sm:items-baseline sm:justify-between sm:gap-4"
                    >
                      <dt class="shrink-0 text-muted-foreground">{row.label}</dt>
                      <dd class="font-mono font-medium text-foreground sm:text-right">
                        {row.value}
                      </dd>
                    </div>
                  {/each}
                </dl>
              </div>
            {/if}
          </div>
        </Card>
      {/each}
    </div>
  </div>
</section>
