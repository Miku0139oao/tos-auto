<script lang="ts">
  import { Tabs as TabsPrimitive } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { cn, type WithElementRef } from '#lib/utils.js';

  let {
    ref = $bindable(null),
    class: className,
    children,
    ...rest
  }: WithElementRef<TabsPrimitive.ContentProps> & { class?: string; children?: Snippet } = $props();
</script>

<TabsPrimitive.Content
  bind:ref
  class={cn(
    'rounded-2xl outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50',
    className
  )}
  {...rest}
>
  {@render children?.()}
</TabsPrimitive.Content>