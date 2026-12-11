<script lang="ts">
  import { Accordion as AccordionPrimitive } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { cn, type WithElementRef } from '#lib/utils.js';

  let {
    ref = $bindable(null),
    class: className,
    children,
    ...rest
  }: WithElementRef<AccordionPrimitive.ItemProps> & { class?: string; children?: Snippet } =
    $props();
</script>

<AccordionPrimitive.Item bind:ref class={cn('border-b border-border/70', className)} {...rest}>
  {@render children?.()}
</AccordionPrimitive.Item>
