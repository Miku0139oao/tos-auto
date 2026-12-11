<script lang="ts">
  import { onMount } from 'svelte';
  import { fly } from 'svelte/transition';
  import ChevronRight from 'lucide-svelte/icons/chevron-right';
  import ImageIcon from 'lucide-svelte/icons/image';
  import Search from 'lucide-svelte/icons/search';
  import Swords from 'lucide-svelte/icons/swords';
  import Trophy from 'lucide-svelte/icons/trophy';
  import { Card } from '#lib/components/ui/card/index.js';
  import {
    Tabs,
    TabsContent,
    TabsList,
    TabsTrigger
  } from '#lib/components/ui/tabs/index.js';
  import { showcase, showcaseFor, showcaseNote, showcaseNoteFor } from '#lib/content.js';
  import type { ShowcaseTab } from '#lib/content.js';
  import { live } from '#lib/live.svelte.js';
  import type { LiveExtreme } from '#lib/live.svelte.js';
  import { cn } from '#lib/utils.js';

  const icons = {
    card: Search,
    counter: Swords,
    rank: Trophy,
    image: ImageIcon
  } as const;

  // 以即時資料覆寫「通關排行」分頁：關卡、隊伍數與前三名隊長都來自 DB。
  function applyExtreme(tabs: ShowcaseTab[], extreme: LiveExtreme | null): ShowcaseTab[] {
    if (!extreme || extreme.leaders.length === 0) return tabs;
    const name = extreme.stage_name || '熱門關卡';
    return tabs.map((tab) => {
      if (tab.id !== 'rank') return tab;
      return {
        ...tab,
        question: `「${name}」目前誰通了？`,
        tool: { ...tab.tool, input: name, meta: `${extreme.teams} 隊通關紀錄` },
        answerTitle: `${name} · 熱門隊長排行`,
        rows: extreme.leaders.map((leader, index) => ({
          label: `#${index + 1} ${leader.name}`,
          value: `${leader.teams} 隊`
        }))
      };
    });
  }

  const tabs = $derived(applyExtreme(live.stats ? showcaseFor(live.stats) : showcase, live.extreme));
  const note = $derived(live.stats ? showcaseNoteFor(live.stats) : showcaseNote);

  let active = $state(showcase[0].id);
  let reducedMotion = $state(false);

  onMount(() => {
    reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  });
</script>

<section id="showcase">
  <div class="mx-auto max-w-6xl px-4 py-12 sm:px-6 md:py-16">
    <div class="mx-auto max-w-2xl text-center">
      <h2 class="text-balance text-3xl font-bold tracking-tight md:text-4xl">看看它怎麼回答</h2>
      <p class="mt-3 text-sm leading-relaxed text-muted-foreground sm:text-base">
        從卡片別名、敵技對策、極限通關排行到可直接分享的圖卡，全由真實資料查出。
      </p>
    </div>

    <Tabs bind:value={active} class="mt-8 items-center">
      <TabsList aria-label="使用情境" class="h-auto flex-wrap justify-center gap-0.5 sm:gap-1">
        {#each tabs as tab (tab.id)}
          {@const Icon = icons[tab.id as keyof typeof icons]}
          <TabsTrigger value={tab.id} class="gap-1.5 px-2.5 text-xs sm:gap-2 sm:px-4 sm:text-sm">
            <Icon class="size-3.5 shrink-0 sm:size-4" aria-hidden="true" />
            <span>{tab.label}</span>
          </TabsTrigger>
        {/each}
      </TabsList>

      {#each showcase as tab (tab.id)}
        <TabsContent value={tab.id} class="mt-4 w-full">
          <div
            in:fly={{ y: reducedMotion ? 0 : 8, duration: reducedMotion ? 0 : 180 }}
            class="mx-auto w-full max-w-3xl"
          >
            <Card as="article" class="p-5 sm:p-6 md:p-8">
              <p class="flex items-start gap-2 text-sm leading-relaxed">
                <span
                  class="inline-flex shrink-0 items-center gap-0.5 pt-0.5 font-mono text-xs text-muted-foreground"
                >
                  <span>你</span>
                  <ChevronRight class="size-3.5" aria-hidden="true" />
                </span>
                <span>{tab.question}</span>
              </p>

              <div
                class="mt-4 flex flex-wrap items-center gap-x-2 gap-y-1 border-y border-border/70 py-2.5 font-mono text-xs"
              >
                <span class="font-medium text-primary-text">{tab.tool.name}</span>
                <span class="text-muted-foreground" aria-hidden="true">·</span>
                <span class="text-foreground/90">{tab.tool.input}</span>
                <span class="ms-auto tabular-nums text-muted-foreground">{tab.tool.meta}</span>
              </div>

              <div class="mt-4">
                <p class="text-sm font-semibold">{tab.answerTitle}</p>

                {#if tab.rows.length > 0}
                  <dl class="mt-2 divide-y divide-border/60">
                    {#each tab.rows as row (row.label)}
                      <div
                        class="flex flex-col gap-1 py-2.5 text-sm sm:flex-row sm:items-baseline sm:justify-between sm:gap-6"
                      >
                        <dt
                          class={cn(
                            'shrink-0',
                            tab.id === 'rank'
                              ? 'font-medium text-foreground'
                              : 'text-muted-foreground'
                          )}
                        >
                          {row.label}
                        </dt>
                        <dd
                          class={cn(
                            'font-medium tabular-nums',
                            tab.id === 'rank'
                              ? 'font-mono text-primary-text sm:text-right'
                              : 'text-foreground sm:text-right'
                          )}
                        >
                          {row.value}
                        </dd>
                      </div>
                    {/each}
                  </dl>
                {/if}

                {#if tab.image}
                  <div class="mt-4">
                    {#if tab.image.lightSrc}
                      <img
                        src={tab.image.lightSrc}
                        alt={tab.image.alt}
                        width={tab.image.width}
                        height={tab.image.height}
                        class="block h-auto w-full rounded-xl border border-border shadow-md shadow-zinc-950/10 dark:hidden"
                      />
                      <img
                        src={tab.image.src}
                        alt={tab.image.alt}
                        width={tab.image.width}
                        height={tab.image.height}
                        class="hidden h-auto w-full rounded-xl border border-border shadow-md dark:block dark:shadow-black/40"
                      />
                    {:else}
                      <img
                        src={tab.image.src}
                        alt={tab.image.alt}
                        width={tab.image.width}
                        height={tab.image.height}
                        class="h-auto w-full rounded-xl border border-border shadow-md shadow-zinc-950/10 dark:shadow-black/40"
                      />
                    {/if}
                  </div>
                {/if}
              </div>

              <p class="mt-4 text-xs leading-relaxed text-muted-foreground">{tab.note}</p>
            </Card>
          </div>
        </TabsContent>
      {/each}
    </Tabs>

    <p class="mt-6 text-center font-mono text-xs text-muted-foreground">{note}</p>
  </div>
</section>
