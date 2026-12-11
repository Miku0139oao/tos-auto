<script lang="ts">
  import {
    Blocks,
    Check,
    ChevronRight,
    Database,
    GitMerge,
    Sparkles,
    Terminal
  } from 'lucide-svelte';
  import { features } from '#lib/content.js';
  import { cn } from '#lib/utils.js';

  const icons = {
    sparkles: Sparkles,
    blocks: Blocks,
    database: Database,
    merge: GitMerge,
    terminal: Terminal
  } as const;
</script>

<section id="features">
  <div class="mx-auto max-w-6xl px-4 py-16 sm:px-6 md:py-24">
    <div class="max-w-2xl">
      <h2 class="text-balance text-3xl font-bold tracking-tight md:text-4xl">一個檔案，五種用法。</h2>
    </div>

    <div class="mt-10 grid grid-cols-1 gap-4 md:mt-12 md:grid-cols-3">
      {#each features as feature (feature.id)}
        {@const Icon = icons[feature.icon]}
        <article
          class={cn(
            'flex flex-col rounded-2xl border border-border bg-card/80 p-6 transition-colors duration-200 hover:border-zinc-300 dark:hover:border-zinc-700 md:p-7',
            feature.span === 2 && 'md:col-span-2',
            feature.span === 3 && 'md:col-span-3'
          )}
        >
          <div class="flex items-center gap-2.5">
            <Icon class="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
            <h3 class="text-base font-semibold tracking-tight">{feature.title}</h3>
          </div>

          <p class="mt-3 max-w-prose text-sm leading-relaxed text-muted-foreground">
            {feature.description}
          </p>

          <div class="mt-auto pt-6 @container">
            {#if feature.visual === 'chat'}
              <div>
                <p class="flex items-start gap-2 text-sm leading-relaxed">
                  <span class="shrink-0 pt-px font-mono text-xs text-muted-foreground">你 ›</span>
                  <span>{feature.prompt}</span>
                </p>
                <div class="mt-4 flex flex-wrap items-center gap-x-2 gap-y-1.5">
                  {#each feature.chips as chip (chip)}
                    <code
                      class="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground"
                    >
                      {chip}
                    </code>
                  {/each}
                  <span class="font-mono text-[11px] font-medium text-primary-text">
                    {feature.result}
                  </span>
                </div>
                <p class="mt-4 border-t border-border/60 pt-3 text-sm leading-relaxed text-muted-foreground">
                  {feature.answer}
                </p>
              </div>
            {:else if feature.visual === 'tools'}
              <dl class="divide-y divide-border/60 font-mono text-xs">
                {#each feature.groups as group (group.label)}
                  <div class="flex items-center justify-between gap-3 py-2 first:pt-0 last:pb-0">
                    <dt class="text-muted-foreground">{group.label}</dt>
                    <dd class="font-medium">{group.tool}</dd>
                  </div>
                {/each}
              </dl>
            {:else if feature.visual === 'stats'}
              <dl class="divide-y divide-border/60 font-mono text-xs">
                {#each feature.rows as row (row.label)}
                  <div class="flex items-center justify-between gap-3 py-2 first:pt-0 last:pb-0">
                    <dt class="text-muted-foreground">{row.label}</dt>
                    <dd class="font-medium">{row.value}</dd>
                  </div>
                {/each}
              </dl>
            {:else if feature.visual === 'merge'}
              <ul class="divide-y divide-border/60 font-mono text-xs">
                {#each feature.rows as row (row.label)}
                  <li
                    class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2.5 first:pt-0 last:pb-0"
                  >
                    <span class="text-muted-foreground">{row.label}</span>
                    <span class="flex items-center gap-1.5 font-medium text-foreground">
                      <Check class="size-3.5 shrink-0 text-primary-text" aria-hidden="true" />
                      {row.value}
                    </span>
                  </li>
                {/each}
              </ul>
            {:else}
              <div class="grid gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)] lg:items-start">
                <ol class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                  {#each feature.steps as step, i (step)}
                    <li class="rounded-full border border-border/70 px-3 py-1.5">
                      {step}
                    </li>
                    {#if i < feature.steps.length - 1}
                      <ChevronRight
                        class="size-3.5 shrink-0 text-muted-foreground/60"
                        aria-hidden="true"
                      />
                    {/if}
                  {/each}
                </ol>
                <div class="min-w-0 font-mono text-xs leading-relaxed">
                  <p class="truncate text-muted-foreground">$ {feature.command}</p>
                  <p class="mt-2 text-primary-text">{feature.okLine}</p>
                </div>
              </div>
            {/if}
          </div>
        </article>
      {/each}
    </div>
  </div>
</section>
