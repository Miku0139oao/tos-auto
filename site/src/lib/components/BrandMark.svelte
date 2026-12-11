<script lang="ts">
  let { class: className = 'size-8' }: { class?: string } = $props();
</script>

<img
  src="brand-icon.png"
  alt=""
  width="256"
  height="256"
  class="{className} shrink-0 rounded-lg object-contain select-none"
  aria-hidden="true"
  draggable="false"
/>
