<script lang="ts">
  import ArrowUp from 'lucide-svelte/icons/arrow-up';
  import ArrowUpRight from 'lucide-svelte/icons/arrow-up-right';
  import ImageIcon from 'lucide-svelte/icons/image';
  import Sparkles from 'lucide-svelte/icons/sparkles';
  import { links } from '#lib/content.js';

  const chatURL = links.chat;
</script>

<figure class="mx-auto w-full max-w-[440px] lg:justify-self-end">
  <div
    class="overflow-hidden rounded-2xl border border-border bg-card text-left shadow-xl shadow-zinc-950/15 dark:shadow-black/60"
  >
    <!-- 視窗列 -->
    <div class="flex items-center justify-between gap-3 border-b border-border/70 px-4 py-2.5">
      <div class="flex min-w-0 items-center gap-2">
        <span class="size-2 shrink-0 rounded-full bg-emerald-500" aria-hidden="true"></span>
        <span class="truncate text-xs font-medium text-foreground">神魔 AI 對話</span>
        <span
          class="shrink-0 rounded-full border border-border px-1.5 py-0.5 text-[10px] text-muted-foreground"
        >
          匿名體驗
        </span>
      </div>
      <a
        href={chatURL}
        class="inline-flex shrink-0 items-center gap-0.5 text-[11px] text-muted-foreground outline-none transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        開啟對話
        <ArrowUpRight class="size-3" aria-hidden="true" />
      </a>
    </div>

    <!-- 對話紀錄 -->
    <div class="space-y-3 px-3.5 py-4" aria-label="AI 對話範例">
      <div class="demo-msg flex justify-end">
        <p
          class="max-w-[85%] rounded-2xl rounded-br-md bg-primary px-3.5 py-2 text-[13px] leading-relaxed text-primary-foreground"
        >
          「為歌姬獻上喝采」地獄級尾王怎麼打？
        </p>
      </div>

      <div class="demo-msg demo-msg-2">
        <p class="flex items-center gap-1.5 text-[11px] text-muted-foreground">
          <Sparkles class="size-3.5 text-primary-text" aria-hidden="true" />
          <span>已查證 · 關卡資料 + 146 組通關隊伍</span>
        </p>
        <div
          class="mt-1.5 rounded-2xl rounded-tl-md border border-border/70 bg-muted/40 px-3.5 py-2.5 text-[13px] leading-relaxed text-foreground"
        >
          <p>尾王有三個麻煩：首消同種 5 組、光禁消、29+ Combo。</p>
          <p class="mt-1.5">
            首消用固定版面或兼具補滿；進王關前存好增傷，29 Combo 靠排珠與延秒扛過去。R10
            記得別首消光，會被反擊 100%。
          </p>
          <p class="mt-1.5 text-muted-foreground">
            目前 146 組投稿的隊長以尼祿、梵帝岡、貝多芬為主。
          </p>
        </div>

        <!-- 後續提示詞 -->
        <div class="mt-2 flex flex-wrap gap-1.5">
          <span
            class="rounded-full border border-border/80 bg-card/75 px-2.5 py-1 text-[11px] text-muted-foreground"
          >
            幫我找解首消同種盾的卡
          </span>
          <span
            class="rounded-full border border-border/80 bg-card/75 px-2.5 py-1 text-[11px] text-muted-foreground"
          >
            生成這關攻略圖卡
          </span>
        </div>
      </div>
    </div>

    <!-- 輸入區（連到實際對話） -->
    <div class="border-t border-border/70 p-3">
      <a
        href={chatURL}
        class="flex items-center gap-2 rounded-xl border border-border bg-background px-3 py-2 outline-none transition-colors hover:border-primary/40 focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        <ImageIcon class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span class="truncate text-xs text-muted-foreground">問關卡、敵技，或貼上背包截圖…</span>
        <span
          class="ml-auto inline-flex size-7 shrink-0 items-center justify-center rounded-lg bg-primary text-primary-foreground"
        >
          <ArrowUp class="size-4" aria-hidden="true" />
        </span>
      </a>
      <div class="mt-1.5 flex items-center justify-between text-[10px] text-muted-foreground">
        <span>Enter 送出 · 圖片上限 2 張</span>
        <span class="font-mono">chat.tos-ai.app</span>
      </div>
    </div>
  </div>

  <figcaption
    class="mt-3 flex flex-col gap-1 text-xs text-muted-foreground sm:flex-row sm:items-center sm:justify-between"
  >
    <a
      href={chatURL}
      class="w-fit rounded bg-muted px-2 py-0.5 font-mono text-foreground outline-none transition-colors hover:bg-muted/70 focus-visible:ring-[3px] focus-visible:ring-ring/50"
    >
      對話與圖卡範例
    </a>
    <span>
      實際回覆風格 · <a class="underline underline-offset-2 hover:text-foreground" href={chatURL}>親自試試</a>
    </span>
  </figcaption>
</figure>

<style>
  @keyframes demo-rise {
    from {
      opacity: 0;
      transform: translateY(8px);
    }
    to {
      opacity: 1;
      transform: none;
    }
  }

  .demo-msg {
    animation: demo-rise 0.5s cubic-bezier(0.2, 0.7, 0.2, 1) both;
  }

  .demo-msg-2 {
    animation-delay: 0.28s;
  }

  @media (prefers-reduced-motion: reduce) {
    .demo-msg,
    .demo-msg-2 {
      animation: none;
    }
  }
</style>
