<script lang="ts">
  import { onMount } from 'svelte';
  import Hero from '#lib/components/Hero.svelte';
  import BentoFeatures from '#lib/components/BentoFeatures.svelte';
  import InteractiveShowcase from '#lib/components/InteractiveShowcase.svelte';
  import InstallSection from '#lib/components/InstallSection.svelte';
  import FaqAndCta from '#lib/components/FaqAndCta.svelte';
  import { loadLive } from '#lib/live.svelte.js';

  onMount(() => {
    void loadLive();
  });
</script>

<main id="main">
  <Hero />
  <BentoFeatures />
  <InteractiveShowcase />
  <InstallSection />
  <FaqAndCta />
</main>
