<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { HTMLAttributes } from 'svelte/elements';
  import { cn } from '#lib/utils.js';

  let {
    class: className,
    children,
    ...rest
  }: HTMLAttributes<HTMLDivElement> & { class?: string; children?: Snippet } = $props();
</script>

<div
  class={cn(
    'rounded-xl border bg-card/80 text-card-foreground shadow-sm shadow-black/5 dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.04)]',
    className
  )}
  {...rest}
>
  {@render children?.()}
</div>
