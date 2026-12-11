<script lang="ts">
  import { Accordion as AccordionPrimitive } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { cn, type WithElementRef } from '#lib/utils.js';

  let {
    ref = $bindable(null),
    class: className,
    children,
    ...rest
  }: WithElementRef<AccordionPrimitive.TriggerProps> & { class?: string; children?: Snippet } =
    $props();
</script>

<AccordionPrimitive.Trigger
  bind:ref
  class={cn(
    'group flex min-h-11 w-full flex-1 items-center justify-between gap-4 py-4 text-left text-sm font-medium outline-none transition-colors hover:text-primary-text focus-visible:ring-[3px] focus-visible:ring-ring/50',
    className
  )}
  {...rest}
>
  {@render children?.()}
</AccordionPrimitive.Trigger>
