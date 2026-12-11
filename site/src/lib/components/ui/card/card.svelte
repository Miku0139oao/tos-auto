<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { HTMLAttributes } from 'svelte/elements';
  import { cn } from '#lib/utils.js';

  let {
    as = 'div',
    class: className,
    children,
    ...rest
  }: HTMLAttributes<HTMLElement> & {
    as?: 'div' | 'article' | 'section';
    class?: string;
    children?: Snippet;
  } = $props();
</script>

<svelte:element
  this={as}
  class={cn(
    'rounded-2xl border border-border bg-card text-card-foreground shadow-sm shadow-zinc-950/[0.04] dark:shadow-[inset_0_1px_0_rgba(255,255,255,0.04)]',
    className
  )}
  {...rest}
>
  {@render children?.()}
</svelte:element>