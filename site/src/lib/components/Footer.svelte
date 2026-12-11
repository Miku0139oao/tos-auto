<script lang="ts">
  import Bug from 'lucide-svelte/icons/bug';
  import Scale from 'lucide-svelte/icons/scale';
  import { footerMeta, links, siteName } from '#lib/content.js';
  import BrandMark from './BrandMark.svelte';
  import GithubIcon from './icons/GithubIcon.svelte';

  const socials = [
    { href: links.repo, label: 'GitHub 專案', icon: GithubIcon },
    { href: links.issues, label: '回報問題', icon: Bug },
    { href: links.license, label: 'MIT 授權', icon: Scale }
  ] as const;
</script>

<footer class="border-t border-border/60">
  <div
    class="mx-auto flex max-w-6xl flex-col items-center justify-between gap-6 px-4 py-10 sm:px-6 md:flex-row"
  >
    <div class="flex items-center gap-3">
      <BrandMark class="size-7" />
      <div class="text-center md:text-left">
        <p class="text-sm font-semibold tracking-tight">{siteName}</p>
        <p class="mt-1 font-mono text-[11px] text-muted-foreground">{footerMeta}</p>
      </div>
    </div>

    <div class="flex items-center gap-1">
      {#each socials as social (social.href)}
        {@const Icon = social.icon}
        <a
          href={social.href}
          target="_blank"
          rel="noopener noreferrer"
          aria-label={social.label}
          title={social.label}
          class="inline-flex size-11 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 md:size-9"
        >
          <Icon class="size-4" aria-hidden="true" />
        </a>
      {/each}
    </div>
  </div>
</footer>
