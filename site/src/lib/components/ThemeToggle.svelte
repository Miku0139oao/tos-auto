<script lang="ts">
  import { onMount } from 'svelte';
  import Moon from 'lucide-svelte/icons/moon';
  import Sun from 'lucide-svelte/icons/sun';

  // 預設深色；app.html 的 inline script 已在首次繪製前套用使用者偏好，這裡只負責同步狀態與切換。
  let dark = $state(true);

  onMount(() => {
    dark = document.documentElement.classList.contains('dark');
  });

  function toggle() {
    dark = !dark;
    document.documentElement.classList.toggle('dark', dark);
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
  class="inline-flex size-11 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 md:size-9"
  aria-label={dark ? '切換為淺色模式' : '切換為深色模式'}
  title={dark ? '切換為淺色模式' : '切換為深色模式'}
>
  {#if dark}
    <Sun class="size-4" aria-hidden="true" />
  {:else}
    <Moon class="size-4" aria-hidden="true" />
  {/if}
</button>
