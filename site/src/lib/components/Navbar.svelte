<script lang="ts">
  import { nav, siteName } from '#lib/content.js';
  import { buttonVariants } from '#lib/components/ui/button/index.js';
  import BrandMark from './BrandMark.svelte';
  import GithubIcon from './icons/GithubIcon.svelte';
  import ThemeToggle from './ThemeToggle.svelte';
</script>

<header class="sticky top-0 z-50 border-b border-border/60 bg-background/70 backdrop-blur-md">
  <div class="mx-auto flex h-16 max-w-6xl items-center justify-between gap-3 px-4 sm:px-6">
    <a
      href="#top"
      class="flex items-center gap-2.5 rounded-md outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      aria-label="{siteName} 首頁"
    >
      <BrandMark class="size-8" />
      <span class="text-sm font-semibold tracking-tight">{siteName}</span>
    </a>

    <nav class="hidden items-center gap-1 md:flex" aria-label="主要導覽">
      {#each nav.links as link (link.href)}
        <a
          href={link.href}
          class="rounded-md px-3 py-2 text-sm text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          {link.label}
        </a>
      {/each}
    </nav>

    <div class="flex items-center gap-1.5">
      <ThemeToggle />
      <a
        href={nav.cta.href}
        target="_blank"
        rel="noopener noreferrer"
        class={buttonVariants({ size: 'lg', class: 'h-11 gap-2 px-4 md:h-9' })}
      >
        <GithubIcon class="size-4" />
        {nav.cta.label}
      </a>
    </div>
  </div>
</header>
