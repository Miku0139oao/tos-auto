<script lang="ts">
  import KeyRound from 'lucide-svelte/icons/key-round';
  import MessageCircle from 'lucide-svelte/icons/message-circle';
  import { buttonVariants } from '#lib/components/ui/button/index.js';
  import ChatDemo from '#lib/components/ChatDemo.svelte';
  import { hero, heroDescription, links } from '#lib/content.js';
  import { live } from '#lib/live.svelte.js';
  import GithubIcon from './icons/GithubIcon.svelte';

  const description = $derived(live.stats ? heroDescription(live.stats) : hero.description);
</script>

<section id="top" class="relative">
  <div class="mx-auto max-w-6xl px-4 pb-12 pt-10 sm:px-6 md:pb-16 md:pt-16">
    <div class="grid items-center gap-10 lg:grid-cols-[minmax(0,1.08fr)_minmax(0,0.92fr)] lg:gap-12">
      <div class="min-w-0">
        <h1 class="text-balance text-3xl font-bold tracking-tight sm:text-5xl lg:text-6xl">
          {hero.titleLead}<span class="sm:whitespace-nowrap">{hero.titleMain}</span>
        </h1>

        <p class="mt-5 max-w-prose text-base leading-relaxed text-muted-foreground sm:text-lg">
          {description}
        </p>

        <div class="mt-7 flex w-full flex-col items-stretch gap-3 sm:w-auto sm:flex-row sm:items-center">
          <a
            href={links.chat}
            class={buttonVariants({ size: 'lg', class: 'min-h-11 w-full gap-2 px-5 sm:w-auto' })}
          >
            <MessageCircle class="size-4" aria-hidden="true" />
            <span>開始對話</span>
          </a>
          <a
            href={links.account}
            class={buttonVariants({
              variant: 'outline',
              size: 'lg',
              class: 'min-h-11 w-full gap-2 bg-card px-5 sm:w-auto'
            })}
          >
            <KeyRound class="size-4" aria-hidden="true" />
            <span>帳號中心 / 遠端 MCP</span>
          </a>
          <a
            href={links.repo}
            target="_blank"
            rel="noopener noreferrer"
            class={buttonVariants({
              variant: 'ghost',
              size: 'lg',
              class: 'min-h-11 w-full gap-2 px-4 sm:w-auto'
            })}
          >
            <GithubIcon class="size-4" aria-hidden="true" />
            <span>GitHub</span>
            <span class="sr-only">（於新分頁開啟）</span>
          </a>
        </div>

        <p class="mt-7 font-mono text-xs leading-relaxed text-muted-foreground">
          {hero.proof}
        </p>

        <div class="mt-4 flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground">
          <span>完整收錄五屬與技能標籤</span>
          <ul class="flex items-center gap-3" aria-label="收錄屬性">
            {#each hero.attributes as attr (attr.name)}
              <li class="inline-flex items-center gap-1.5 font-medium text-foreground">
                <span
                  class="size-2 rounded-full"
                  style="background-color: {attr.color}"
                  aria-hidden="true"
                ></span>
                <span>{attr.name}</span>
              </li>
            {/each}
          </ul>
        </div>
      </div>

      <ChatDemo />
    </div>
  </div>
</section>
