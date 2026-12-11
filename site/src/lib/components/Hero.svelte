<script lang="ts">
  import ArrowRight from 'lucide-svelte/icons/arrow-right';
  import { buttonVariants } from '#lib/components/ui/button/index.js';
  import { hero, links } from '#lib/content.js';
</script>

<section id="top" class="relative">
  <div class="relative mx-auto max-w-6xl px-4 pb-16 pt-20 sm:px-6 md:pb-24 md:pt-28">
    <div class="mx-auto flex max-w-3xl flex-col items-center text-center">
      <h1 class="text-balance text-4xl font-bold tracking-tight sm:text-5xl md:text-6xl">
        {hero.titleLead}<span class="whitespace-nowrap">{hero.titleMain}</span>
      </h1>

      <p class="mt-6 max-w-prose text-balance text-base leading-relaxed text-muted-foreground sm:text-lg">
        {hero.description}
      </p>

      <div class="mt-8 flex w-full flex-col items-center justify-center gap-3 sm:w-auto sm:flex-row">
        <a
          href={links.repo}
          target="_blank"
          rel="noopener noreferrer"
          class={buttonVariants({ size: 'lg', class: 'w-full gap-2 px-5 sm:w-auto' })}
        >
          取得專案
          <ArrowRight class="size-4" aria-hidden="true" />
        </a>
        <a
          href="#features"
          class={buttonVariants({
            variant: 'outline',
            size: 'lg',
            class: 'h-11 w-full bg-card/40 px-5 sm:w-auto'
          })}
        >
          看看能做什麼
        </a>
      </div>

      <p class="mt-8 font-mono text-xs tracking-wide text-muted-foreground">{hero.proof}</p>
    </div>
  </div>
</section>
