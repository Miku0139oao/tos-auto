<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { HTMLButtonAttributes } from 'svelte/elements';
  import { buttonVariants, type ButtonSize, type ButtonVariant } from './button-variants.js';

  let {
    class: className,
    variant = 'default',
    size = 'default',
    type = 'button',
    children,
    ...rest
  }: HTMLButtonAttributes & {
    class?: string;
    variant?: ButtonVariant;
    size?: ButtonSize;
    children?: Snippet;
  } = $props();
</script>

<button type={type} class={buttonVariants({ variant, size, class: className })} {...rest}>
  {@render children?.()}
</button>
