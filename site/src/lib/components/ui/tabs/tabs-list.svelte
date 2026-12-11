<script lang="ts">
  import { Tabs as TabsPrimitive } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { cn, type WithElementRef } from '#lib/utils.js';

  let {
    ref = $bindable(null),
    class: className,
    children,
    ...rest
  }: WithElementRef<TabsPrimitive.ListProps> & { class?: string; children?: Snippet } = $props();
</script>

<TabsPrimitive.List
  bind:ref
  class={cn(
    'inline-flex h-12 max-w-full items-center justify-start gap-1 overflow-x-auto border-b border-border bg-transparent p-0 text-muted-foreground md:h-11',
    className
  )}
  {...rest}
>
  {@render children?.()}
</TabsPrimitive.List>