<script lang="ts">
  import { Accordion as AccordionPrimitive } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { cn, type WithElementRef } from '#lib/utils.js';

  let {
    ref = $bindable(null),
    class: className,
    children,
    ...rest
  }: WithElementRef<AccordionPrimitive.RootProps> & { class?: string; children?: Snippet } =
    $props();
</script>

<AccordionPrimitive.Root bind:ref class={cn('w-full', className)} {...rest}>
  {@render children?.()}
</AccordionPrimitive.Root>
