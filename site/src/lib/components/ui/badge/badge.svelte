<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { HTMLSpanAttributes } from 'svelte/elements';
  import { cn } from '#lib/utils.js';

  type BadgeVariant = 'default' | 'secondary' | 'outline' | 'primary';

  const variants: Record<BadgeVariant, string> = {
    default: 'border-transparent bg-primary text-primary-foreground',
    secondary: 'border-transparent bg-secondary text-secondary-foreground',
    outline: 'border-border text-foreground',
    primary: 'border-primary/30 bg-primary/10 text-primary-text'
  };

  let {
    class: className,
    variant = 'default',
    children,
    ...rest
  }: HTMLSpanAttributes & {
    class?: string;
    variant?: BadgeVariant;
    children?: Snippet;
  } = $props();
</script>

<span
  class={cn(
    'inline-flex items-center rounded-full border px-2.5 py-0.5 text-xs font-medium transition-colors',
    variants[variant],
    className
  )}
  {...rest}
>
  {@render children?.()}
</span>
