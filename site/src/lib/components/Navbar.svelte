<script lang="ts">
  import Menu from 'lucide-svelte/icons/menu';
  import X from 'lucide-svelte/icons/x';
  import { nav, siteName } from '#lib/content.js';
  import { buttonVariants } from '#lib/components/ui/button/index.js';
  import BrandMark from './BrandMark.svelte';
  import GithubIcon from './icons/GithubIcon.svelte';
  import ThemeToggle from './ThemeToggle.svelte';

  let menuOpen = $state(false);

  function closeMenu() {
    menuOpen = false;
  }

  function handleKeydown(event: KeyboardEvent) {
    if (event.key === 'Escape' && menuOpen) {
      menuOpen = false;
    }
  }
</script>

<svelte:window onkeydown={handleKeydown} />

<header class="sticky top-0 z-50 border-b border-border/80 bg-background/85 backdrop-blur-md">
  <div class="mx-auto flex h-16 max-w-6xl items-center justify-between gap-3 px-4 sm:px-6">
    <a
      href="#top"
      class="inline-flex min-h-11 shrink-0 items-center gap-2 rounded-md px-1.5 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      aria-label="{siteName} 首頁"
    >
      <BrandMark class="size-8" />
      <span class="whitespace-nowrap text-sm font-semibold tracking-tight">{siteName}</span>
    </a>

    <nav class="hidden items-center gap-1 md:flex" aria-label="主要導覽">
      {#each nav.links as link (link.href)}
        <a
          href={link.href}
          class="inline-flex min-h-11 items-center rounded-md px-3 py-2 text-sm text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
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
        class={buttonVariants({ size: 'lg', class: 'min-h-11 gap-2 px-3 sm:px-4' })}
      >
        <GithubIcon class="size-4" aria-hidden="true" />
        <span>{nav.cta.label}</span>
        <span class="sr-only">（於新分頁開啟）</span>
      </a>
      <button
        type="button"
        class="inline-flex size-11 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 md:hidden"
        aria-expanded={menuOpen}
        aria-controls="mobile-nav"
        aria-label={menuOpen ? '關閉導覽選單' : '開啟導覽選單'}
        onclick={() => (menuOpen = !menuOpen)}
      >
        {#if menuOpen}
          <X class="size-5" aria-hidden="true" />
        {:else}
          <Menu class="size-5" aria-hidden="true" />
        {/if}
      </button>
    </div>
  </div>

  {#if menuOpen}
    <nav
      id="mobile-nav"
      aria-label="行動裝置導覽"
      class="border-t border-border bg-background px-4 py-3 md:hidden"
    >
      <ul class="flex flex-col gap-1">
        {#each nav.links as link (link.href)}
          <li>
            <a
              href={link.href}
              onclick={closeMenu}
              class="flex min-h-11 items-center rounded-md px-3 text-sm font-medium text-foreground transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
            >
              {link.label}
            </a>
          </li>
        {/each}
      </ul>
    </nav>
  {/if}
</header>
