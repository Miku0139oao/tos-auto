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

<TabsPrimitive.Content bind:ref class={cn('outline-none', className)} {...rest}>
  {@render children?.()}
</TabsPrimitive.Content>
