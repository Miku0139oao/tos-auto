<script lang="ts">
  import ArrowRight from 'lucide-svelte/icons/arrow-right';
  import Check from 'lucide-svelte/icons/check';
  import Copy from 'lucide-svelte/icons/copy';
  import Globe from 'lucide-svelte/icons/globe';
  import KeyRound from 'lucide-svelte/icons/key-round';
  import Terminal from 'lucide-svelte/icons/terminal';
  import { Badge } from '#lib/components/ui/badge/index.js';
  import { Button, buttonVariants } from '#lib/components/ui/button/index.js';
  import { Tabs, TabsContent, TabsList, TabsTrigger } from '#lib/components/ui/tabs/index.js';
  import { installSection } from '#lib/content.js';

  let activeClient = $state(installSection.clients[0].id);
  let copiedId = $state<string | null>(null);
  let copyTimer: ReturnType<typeof setTimeout> | undefined;

  async function copyText(id: string, text: string) {
    try {
      await navigator.clipboard.writeText(text);
      copiedId = id;
      clearTimeout(copyTimer);
      copyTimer = setTimeout(() => {
        copiedId = null;
      }, 1800);
    } catch {
      // 不支援剪貼簿 API 時略過提示，指令本身仍可直接選取複製。
    }
  }
</script>

<section id="install" class="border-y border-border/70 bg-card/40">
  <div class="mx-auto max-w-6xl px-4 py-12 sm:px-6 md:py-16">
    <div class="max-w-2xl">
      <h2 class="text-balance text-3xl font-bold tracking-tight md:text-4xl">
        {installSection.title}
      </h2>
      <p class="mt-3 max-w-prose text-sm leading-relaxed text-muted-foreground sm:text-base">
        {installSection.description}
      </p>
    </div>

    <div class="mt-8 rounded-2xl border border-primary/30 bg-background p-5 sm:p-6">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-2.5">
          <span
            class="inline-flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/15 text-primary-text"
          >
            <Globe class="size-4" aria-hidden="true" />
          </span>
          <h3 class="text-lg font-semibold tracking-tight">{installSection.hosted.title}</h3>
        </div>
        <Badge variant="secondary" class="font-mono text-xs">{installSection.hosted.badge}</Badge>
      </div>

      <p class="mt-3 max-w-prose text-sm leading-relaxed text-muted-foreground">
        {installSection.hosted.subtitle}
      </p>

      <div
        class="mt-4 flex min-w-0 items-center justify-between gap-2 rounded-xl border border-border bg-card px-3.5 py-2.5"
      >
        <div class="min-w-0 flex-1">
          <div class="text-xs text-muted-foreground">{installSection.hosted.endpointLabel}</div>
          <code class="block break-all font-mono text-sm text-foreground"
            >{installSection.hosted.endpoint}</code
          >
        </div>
        <Button
          variant="ghost"
          size="sm"
          class="min-h-11 min-w-11 shrink-0 gap-1.5 px-2.5 text-xs"
          onclick={() => copyText('hosted-endpoint', installSection.hosted.endpoint)}
          aria-label="複製遠端 MCP 端點網址"
        >
          {#if copiedId === 'hosted-endpoint'}
            <Check class="size-3.5 text-primary-text" aria-hidden="true" />
            <span class="text-primary-text">已複製</span>
          {:else}
            <Copy class="size-3.5" aria-hidden="true" />
            <span class="hidden sm:inline">複製端點</span>
          {/if}
        </Button>
      </div>

      <ol class="mt-4 grid gap-2.5 text-sm text-muted-foreground md:grid-cols-3">
        {#each installSection.hosted.steps as stepText, idx (idx)}
          <li class="flex items-start gap-2.5 rounded-xl border border-border/70 bg-card/60 p-3">
            <span
              class="inline-flex size-5 shrink-0 items-center justify-center rounded-full bg-primary/15 font-mono text-xs font-semibold text-primary-text tabular-nums"
            >
              {idx + 1}
            </span>
            <span class="leading-relaxed">{stepText}</span>
          </li>
        {/each}
      </ol>

      <div class="mt-5 flex flex-wrap items-center gap-3">
        <a
          href={installSection.hosted.primaryCta.href}
          class={buttonVariants({ size: 'lg', class: 'min-h-11 gap-2 px-5' })}
        >
          <KeyRound class="size-4" aria-hidden="true" />
          <span>{installSection.hosted.primaryCta.label}</span>
        </a>
        <a
          href={installSection.hosted.secondaryCta.href}
          class={buttonVariants({
            variant: 'outline',
            size: 'lg',
            class: 'min-h-11 gap-2 bg-card px-5'
          })}
        >
          <span>{installSection.hosted.secondaryCta.label}</span>
          <ArrowRight class="size-4" aria-hidden="true" />
        </a>
      </div>
      <p class="mt-3 text-xs text-muted-foreground">{installSection.hosted.note}</p>
    </div>

    <div class="mt-10">
      <h3 class="text-lg font-semibold tracking-tight">本機建置與離線自架</h3>
    </div>

    <dl class="mt-4 grid gap-4 sm:grid-cols-3">
      {#each installSection.roles as item (item.name)}
        <div class="flex flex-col gap-1.5 border-t border-border/70 pt-3">
          <dt>
            <Badge variant="secondary" class="font-mono text-xs">{item.name}</Badge>
          </dt>
          <dd class="text-xs leading-relaxed text-muted-foreground">{item.role}</dd>
        </div>
      {/each}
    </dl>

    <ol class="mt-8 divide-y divide-border/80 border-t border-border/80">
      {#each installSection.steps as item (item.step)}
        <li
          class="grid grid-cols-1 gap-4 py-6 lg:grid-cols-[minmax(0,0.82fr)_minmax(0,1.18fr)] lg:items-center"
        >
          <div class="min-w-0">
            <div class="flex items-center gap-2.5">
              <span
                class="inline-flex size-7 shrink-0 items-center justify-center rounded-full bg-primary/15 font-mono text-xs font-semibold text-primary-text tabular-nums"
              >
                {item.step}
              </span>
              <h3 class="text-base font-semibold tracking-tight">{item.title}</h3>
            </div>
            <p class="mt-2 text-sm leading-relaxed text-muted-foreground">{item.hint}</p>
          </div>

          <div
            class="flex min-w-0 items-start justify-between gap-2 rounded-xl border border-border bg-background px-3.5 py-2.5"
          >
            <pre class="min-w-0 flex-1 whitespace-pre-wrap break-all py-1.5 font-mono text-xs leading-relaxed text-foreground sm:break-words"><code
                >{item.command}</code
              ></pre>
            <Button
              variant="ghost"
              size="sm"
              class="min-h-11 min-w-11 shrink-0 gap-1.5 px-2.5 text-xs"
              onclick={() => copyText(`step-${item.step}`, item.command)}
              aria-label={`複製步驟 ${item.step} 指令`}
            >
              {#if copiedId === `step-${item.step}`}
                <Check class="size-3.5 text-primary-text" aria-hidden="true" />
                <span class="text-primary-text">已複製</span>
              {:else}
                <Copy class="size-3.5" aria-hidden="true" />
                <span class="hidden sm:inline">複製</span>
              {/if}
            </Button>
          </div>
        </li>
      {/each}

      <li
        class="grid grid-cols-1 gap-4 py-6 lg:grid-cols-[minmax(0,0.82fr)_minmax(0,1.18fr)] lg:items-start"
      >
        <div class="min-w-0">
          <div class="flex items-center gap-2.5">
            <span
              class="inline-flex size-7 shrink-0 items-center justify-center rounded-full bg-primary/15 font-mono text-xs font-semibold text-primary-text tabular-nums"
            >
              {installSection.step3.step}
            </span>
            <h3 class="text-base font-semibold tracking-tight">{installSection.step3.title}</h3>
          </div>
          <p class="mt-2 text-sm leading-relaxed text-muted-foreground">
            {installSection.step3.hint}
          </p>
          <p class="mt-3 inline-flex items-center gap-1.5 font-mono text-xs text-primary-text">
            <Check class="size-3.5 shrink-0" aria-hidden="true" />
            <span>{installSection.okLine}</span>
          </p>
        </div>

        <div class="min-w-0">
          <Tabs bind:value={activeClient}>
            <TabsList aria-label="選擇 AI 工具設定方式" class="h-auto flex-wrap">
              {#each installSection.clients as client (client.id)}
                <TabsTrigger value={client.id} class="gap-1.5 px-2.5 text-xs sm:px-3 sm:text-sm">
                  <Terminal class="size-3.5 shrink-0" aria-hidden="true" />
                  <span>{client.label}</span>
                </TabsTrigger>
              {/each}
            </TabsList>

            {#each installSection.clients as client (client.id)}
              <TabsContent value={client.id} class="mt-3">
                <p class="mb-2 text-xs text-muted-foreground">{client.hint}</p>
                <div
                  class="flex min-w-0 items-start justify-between gap-2 rounded-xl border border-border bg-background px-3.5 py-2.5"
                >
                  <pre class="min-w-0 flex-1 whitespace-pre-wrap break-all py-1.5 font-mono text-xs leading-relaxed text-foreground sm:break-words"><code
                      >{client.code}</code
                    ></pre>
                  <Button
                    variant="ghost"
                    size="sm"
                    class="min-h-11 min-w-11 shrink-0 gap-1.5 px-2.5 text-xs"
                    onclick={() => copyText(`client-${client.id}`, client.code)}
                    aria-label={`複製 ${client.label} 設定`}
                  >
                    {#if copiedId === `client-${client.id}`}
                      <Check class="size-3.5 text-primary-text" aria-hidden="true" />
                      <span class="text-primary-text">已複製</span>
                    {:else}
                      <Copy class="size-3.5" aria-hidden="true" />
                      <span class="hidden sm:inline">複製</span>
                    {/if}
                  </Button>
                </div>
              </TabsContent>
            {/each}
          </Tabs>
        </div>
      </li>
    </ol>
  </div>
</section>
