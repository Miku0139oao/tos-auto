<script lang="ts">
  import { Tabs as TabsPrimitive } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { cn, type WithElementRef } from '#lib/utils.js';

  let {
    ref = $bindable(null),
    class: className,
    value = $bindable(''),
    children,
    ...rest
  }: WithElementRef<TabsPrimitive.RootProps> & { class?: string; children?: Snippet } = $props();
</script>

<TabsPrimitive.Root bind:ref bind:value class={cn('flex flex-col gap-6', className)} {...rest}>
  {@render children?.()}
</TabsPrimitive.Root>
