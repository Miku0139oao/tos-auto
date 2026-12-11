<script lang="ts">
  import ArrowRight from 'lucide-svelte/icons/arrow-right';
  import ChevronDown from 'lucide-svelte/icons/chevron-down';
  import {
    Accordion,
    AccordionContent,
    AccordionHeader,
    AccordionItem,
    AccordionTrigger
  } from '#lib/components/ui/accordion/index.js';
  import { buttonVariants } from '#lib/components/ui/button/index.js';
  import { cta, faqs, links } from '#lib/content.js';
</script>

<section id="faq">
  <div class="mx-auto max-w-6xl px-4 py-16 sm:px-6 md:py-24">
    <div class="grid gap-10 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.6fr)] lg:gap-16">
      <div>
        <h2 class="text-3xl font-bold tracking-tight md:text-4xl">常見問題</h2>
        <p class="mt-4 max-w-prose leading-relaxed text-muted-foreground">沒找到答案？開一個 issue。</p>
        <a
          href={links.issues}
          target="_blank"
          rel="noopener noreferrer"
          class="mt-4 inline-flex items-center gap-1.5 rounded-md text-sm font-medium text-primary-text outline-none transition-colors hover:text-primary-text/80 focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          前往 Issues
          <ArrowRight class="size-4" aria-hidden="true" />
        </a>
      </div>

      <Accordion type="single">
        {#each faqs as item, i (item.question)}
          <AccordionItem value={`faq-${i}`} class={i === faqs.length - 1 ? 'border-b-0' : ''}>
            <AccordionHeader>
              <AccordionTrigger>
                {item.question}
                <ChevronDown
                  class="size-4 shrink-0 text-muted-foreground transition-transform duration-200 group-data-[state=open]:rotate-180"
                  aria-hidden="true"
                />
              </AccordionTrigger>
            </AccordionHeader>
            <AccordionContent>{item.answer}</AccordionContent>
          </AccordionItem>
        {/each}
      </Accordion>
    </div>

    <div class="mt-20 md:mt-28">
      <div class="mx-auto max-w-2xl text-center">
        <h2 class="text-balance text-3xl font-bold tracking-tight md:text-4xl">{cta.title}</h2>
        <p class="mx-auto mt-4 max-w-prose text-balance leading-relaxed text-muted-foreground">
          {cta.description}
        </p>
        <div class="mt-8 flex flex-col items-center justify-center gap-3 sm:flex-row">
          <a
            href={cta.primary.href}
            target="_blank"
            rel="noopener noreferrer"
            class={buttonVariants({ size: 'lg', class: 'w-full gap-2 px-5 sm:w-auto' })}
          >
            {cta.primary.label}
            <ArrowRight class="size-4" aria-hidden="true" />
          </a>
          <a
            href={cta.secondary.href}
            target="_blank"
            rel="noopener noreferrer"
            class={buttonVariants({
              variant: 'outline',
              size: 'lg',
              class: 'h-11 w-full bg-background/40 px-5 sm:w-auto'
            })}
          >
            {cta.secondary.label}
          </a>
        </div>
      </div>
    </div>
  </div>
</section>
