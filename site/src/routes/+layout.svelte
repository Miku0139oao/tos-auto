<script lang="ts">
  import '../app.css';
  import Navbar from '#lib/components/Navbar.svelte';
  import Footer from '#lib/components/Footer.svelte';
  import { hero } from '#lib/content.js';

  let { children } = $props();
</script>

<svelte:head>
  <meta name="description" content={hero.description} />
</svelte:head>

<a
  href="#main"
  class="sr-only focus:not-sr-only focus:absolute focus:left-4 focus:top-4 focus:z-[100] focus:rounded-md focus:bg-primary focus:px-4 focus:py-2 focus:text-sm focus:font-medium focus:text-primary-foreground"
>
  跳到主要內容
</a>

<Navbar />
{@render children()}
<Footer />
