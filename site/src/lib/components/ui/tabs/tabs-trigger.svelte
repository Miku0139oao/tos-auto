<script lang="ts">
  import { Tabs as TabsPrimitive } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { cn, type WithElementRef } from '#lib/utils.js';

  let {
    ref = $bindable(null),
    class: className,
    children,
    ...rest
  }: WithElementRef<TabsPrimitive.TriggerProps> & { class?: string; children?: Snippet } = $props();
</script>

<TabsPrimitive.Trigger
  bind:ref
  class={cn(
    '-mb-px inline-flex h-12 min-h-11 shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-none border-b-2 border-transparent px-3 text-sm font-medium outline-none transition-colors hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-50 data-[state=active]:border-primary data-[state=active]:text-foreground md:h-11 md:min-h-10',
    className
  )}
  {...rest}
>
  {@render children?.()}
</TabsPrimitive.Trigger>