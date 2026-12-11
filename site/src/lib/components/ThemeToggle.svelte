<script lang="ts">
  import { onMount } from 'svelte';
  import Moon from 'lucide-svelte/icons/moon';
  import Sun from 'lucide-svelte/icons/sun';

  let dark = $state(true);

  function syncThemeMeta(isDark: boolean) {
    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute('content', isDark ? '#09090b' : '#fafafa');
  }

  onMount(() => {
    dark = document.documentElement.classList.contains('dark');
    syncThemeMeta(dark);
  });

  function toggle() {
    dark = !dark;
    document.documentElement.classList.toggle('dark', dark);
    syncThemeMeta(dark);
    try {
      localStorage.setItem('theme', dark ? 'dark' : 'light');
    } catch {
      // 私密模式等無法寫入儲存時，切換仍可在本次瀏覽生效。
    }
  }
</script>

<button
  type="button"
  onclick={toggle}
  class="inline-flex size-11 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
  aria-label={dark ? '切換為淺色模式' : '切換為深色模式'}
  title={dark ? '切換為淺色模式' : '切換為深色模式'}
>
  {#if dark}
    <Sun class="size-4" aria-hidden="true" />
  {:else}
    <Moon class="size-4" aria-hidden="true" />
  {/if}
</button>
