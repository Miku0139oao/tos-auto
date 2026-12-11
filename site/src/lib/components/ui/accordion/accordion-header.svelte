<script lang="ts">
  import { Accordion as AccordionPrimitive } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { cn, type WithElementRef } from '#lib/utils.js';

  let {
    ref = $bindable(null),
    class: className,
    children,
    ...rest
  }: WithElementRef<AccordionPrimitive.HeaderProps> & { class?: string; children?: Snippet } =
    $props();
</script>

<AccordionPrimitive.Header bind:ref class={cn('flex', className)} {...rest}>
  {@render children?.()}
</AccordionPrimitive.Header>
