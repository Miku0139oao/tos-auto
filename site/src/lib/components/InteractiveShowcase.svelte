<script lang="ts">
  import { fly } from 'svelte/transition';
  import Search from 'lucide-svelte/icons/search';
  import Swords from 'lucide-svelte/icons/swords';
  import Trophy from 'lucide-svelte/icons/trophy';
  import {
    Tabs,
    TabsContent,
    TabsList,
    TabsTrigger
  } from '#lib/components/ui/tabs/index.js';
  import { showcase, showcaseNote } from '#lib/content.js';
  import { cn } from '#lib/utils.js';

  const icons = { card: Search, counter: Swords, rank: Trophy } as const;

  let active = $state(showcase[0].id);
</script>

<section id="showcase">
  <div class="mx-auto max-w-6xl px-4 py-16 sm:px-6 md:py-24">
    <div class="mx-auto max-w-2xl text-center">
      <h2 class="text-balance text-3xl font-bold tracking-tight md:text-4xl">看看它怎麼回答</h2>
    </div>

    <Tabs bind:value={active} class="mt-10 items-center">
      <TabsList aria-label="使用情境">
        {#each showcase as tab (tab.id)}
          {@const Icon = icons[tab.id as keyof typeof icons]}
          <TabsTrigger value={tab.id} class="gap-2 px-4">
            <Icon class="hidden size-4 sm:block" aria-hidden="true" />
            {tab.label}
          </TabsTrigger>
        {/each}
      </TabsList>

      {#each showcase as tab (tab.id)}
        <TabsContent value={tab.id} class="w-full">
          <div in:fly={{ y: 8, duration: 200 }} class="mx-auto w-full max-w-3xl">
            <article class="rounded-2xl border border-border bg-card/80 p-5 sm:p-6 md:p-8">
              <p class="text-sm leading-relaxed">
                <span class="mr-2 font-mono text-xs text-muted-foreground">你 ›</span>
                {tab.question}
              </p>

              <div
                class="mt-4 flex flex-wrap items-center gap-x-2 gap-y-1 border-y border-border/60 py-2.5 font-mono text-xs"
              >
                <span class="font-medium text-primary-text">{tab.tool.name}</span>
                <span class="text-muted-foreground/60" aria-hidden="true">·</span>
                <span class="text-foreground/90">{tab.tool.input}</span>
                <span class="ms-auto text-muted-foreground">{tab.tool.meta}</span>
              </div>

              <div class="mt-4">
                <p class="text-sm font-medium">{tab.answerTitle}</p>
                <dl class="mt-2 divide-y divide-border/60">
                  {#each tab.rows as row (row.label)}
                    <div class="flex items-start justify-between gap-4 py-2 text-sm">
                      <dt
                        class={cn(
                          'shrink-0',
                          tab.id === 'rank' ? 'font-mono text-primary-text' : 'text-muted-foreground'
                        )}
                      >
                        {row.label}
                      </dt>
                      <dd class="text-right font-medium">{row.value}</dd>
                    </div>
                  {/each}
                </dl>
              </div>

              <p class="mt-4 text-xs text-muted-foreground">{tab.note}</p>
            </article>
          </div>
        </TabsContent>
      {/each}
    </Tabs>

    <p class="mt-8 text-center font-mono text-xs text-muted-foreground">{showcaseNote}</p>
  </div>
</section>
