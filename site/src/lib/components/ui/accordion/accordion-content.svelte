<script lang="ts">
  import { Accordion as AccordionPrimitive } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import { cn, type WithElementRef } from '#lib/utils.js';

  let {
    ref = $bindable(null),
    class: className,
    children,
    ...rest
  }: WithElementRef<AccordionPrimitive.ContentProps> & { class?: string; children?: Snippet } =
    $props();
</script>

<AccordionPrimitive.Content
  bind:ref
  class={cn('accordion-content overflow-hidden', className)}
  {...rest}
>
  <div class="pb-4 text-sm leading-relaxed text-muted-foreground">
    {@render children?.()}
  </div>
</AccordionPrimitive.Content>
