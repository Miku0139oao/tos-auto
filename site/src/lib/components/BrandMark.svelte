<script lang="ts">
  let { class: className = 'size-8' }: { class?: string } = $props();
</script>

<span
  class="grid {className} shrink-0 place-items-center rounded-lg bg-primary text-primary-foreground shadow-sm"
  aria-hidden="true"
>
  <svg viewBox="0 0 16 16" class="size-[45%]" fill="currentColor">
    <circle cx="4" cy="4" r="1.9"></circle>
    <circle cx="12" cy="4" r="1.9"></circle>
    <circle cx="4" cy="12" r="1.9"></circle>
    <circle cx="12" cy="12" r="1.9"></circle>
  </svg>
</span>
