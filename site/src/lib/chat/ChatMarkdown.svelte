<script lang="ts">
  import { renderSafeFragment } from './markdown.js';

  let {
    text,
    processMode = false
  }: {
    text: string;
    processMode?: boolean;
  } = $props();

  function attachProse(source: string, isProcess: boolean) {
    return (node: HTMLDivElement) => {
      node.replaceChildren(renderSafeFragment(source, { processMode: isProcess }, node.ownerDocument));
    };
  }

  async function handleClick(event: MouseEvent) {
    const target = event.target;
    if (!(target instanceof HTMLElement)) return;
    const btn = target.closest<HTMLButtonElement>('[data-copy-code]');
    if (!btn) return;
    const wrap = btn.closest('.tos-code-wrap');
    const code = wrap?.querySelector('pre code')?.textContent ?? '';
    if (!code) return;
    try {
      await navigator.clipboard.writeText(code);
      const prev = btn.textContent;
      btn.textContent = '已複製';
      btn.classList.add('is-copied');
      setTimeout(() => {
        btn.textContent = prev || '複製';
        btn.classList.remove('is-copied');
      }, 1800);
    } catch {
      // 忽略剪貼簿失敗，保留原始複製選取。
    }
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events -->
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  class="tos-prose {processMode ? 'is-process' : ''}"
  {@attach attachProse(text, processMode)}
  onclick={handleClick}
></div>

<style>
  .tos-prose {
    color: var(--foreground);
    font-size: 0.9375rem;
    line-height: 1.72;
    overflow-wrap: break-word;
  }

  .tos-prose.is-process {
    font-size: 0.84rem;
    line-height: 1.62;
    color: var(--muted-foreground);
  }

  .tos-prose :global(> :first-child) {
    margin-top: 0;
  }

  .tos-prose :global(> :last-child) {
    margin-bottom: 0;
  }

  .tos-prose :global(p) {
    margin: 0.7em 0;
  }

  .tos-prose :global(.tos-md-h1) {
    margin: 1.35em 0 0.5em;
    font-size: 1.125rem;
    font-weight: 650;
    line-height: 1.35;
    letter-spacing: -0.015em;
    color: var(--foreground);
  }

  .tos-prose :global(.tos-md-h2) {
    margin: 1.25em 0 0.45em;
    font-size: 1.02rem;
    font-weight: 600;
    line-height: 1.4;
    letter-spacing: -0.01em;
    color: var(--foreground);
  }

  .tos-prose :global(.tos-md-h3) {
    margin: 1.05em 0 0.35em;
    font-size: 0.94rem;
    font-weight: 600;
    line-height: 1.45;
    color: var(--foreground);
  }

  .tos-prose :global(strong) {
    font-weight: 600;
    color: var(--foreground);
  }

  .tos-prose :global(em) {
    font-style: italic;
  }

  .tos-prose :global(del) {
    opacity: 0.7;
  }

  .tos-prose :global(hr) {
    margin: 1.15em 0;
    border: 0;
    border-top: 1px solid var(--border);
  }

  .tos-prose :global(ul),
  .tos-prose :global(ol) {
    margin: 0.65em 0;
    padding-left: 1.35rem;
  }

  .tos-prose :global(ul) {
    list-style: disc;
  }

  .tos-prose :global(ol) {
    list-style: decimal;
  }

  .tos-prose :global(li) {
    margin: 0.35em 0;
    padding-left: 0.15rem;
  }

  .tos-prose :global(li::marker) {
    color: var(--muted-foreground);
  }

  .tos-prose :global(ul.tos-checklist) {
    list-style: none;
    padding-left: 0;
  }

  .tos-prose :global(li.tos-check-item) {
    display: flex;
    align-items: flex-start;
    gap: 0.5rem;
    padding: 0.35rem 0.55rem;
    margin: 0.32em 0;
    border-radius: 8px;
    border: 1px solid color-mix(in oklab, var(--border) 75%, transparent);
    background: color-mix(in oklab, var(--background) 65%, transparent);
  }

  .tos-prose :global(li.tos-check-item .tos-check-svg) {
    flex-shrink: 0;
    margin-top: 0.22rem;
  }

  .tos-prose :global(li.tos-check-item.is-done .tos-check-svg) {
    color: #16a34a;
  }

  :global(html.dark) .tos-prose :global(li.tos-check-item.is-done .tos-check-svg) {
    color: #4ade80;
  }

  .tos-prose :global(li.tos-check-item.is-pending .tos-check-svg) {
    color: #d97706;
  }

  :global(html.dark) .tos-prose :global(li.tos-check-item.is-pending .tos-check-svg) {
    color: #fbbf24;
  }

  .tos-prose :global(.tos-partial-badge) {
    display: inline-flex;
    align-items: center;
    vertical-align: baseline;
    margin-right: 0.35rem;
    padding: 0.08rem 0.48rem;
    border-radius: 999px;
    border: 1px solid rgba(217, 119, 6, 0.38);
    background: rgba(217, 119, 6, 0.1);
    color: #b45309;
    font-size: 0.72rem;
    font-weight: 600;
    line-height: 1.45;
  }

  :global(html.dark) .tos-prose :global(.tos-partial-badge) {
    border-color: rgba(251, 191, 36, 0.35);
    background: rgba(245, 158, 11, 0.12);
    color: #fcd34d;
  }

  .tos-prose :global(.tos-process-heading) {
    margin: 0.4em 0 0.35em;
    font-size: 0.84rem;
    color: var(--foreground);
  }

  .tos-prose :global(.tos-partial-line) {
    padding: 0.55rem 0.75rem;
    border-radius: 10px;
    border: 1px solid color-mix(in oklab, var(--border) 85%, transparent);
    background: color-mix(in oklab, var(--muted) 45%, transparent);
    font-size: 0.875rem;
    color: var(--muted-foreground);
  }

  .tos-prose :global(code) {
    display: inline;
    box-decoration-break: clone;
    padding: 0.08rem 0.36rem;
    border-radius: 6px;
    border: 1px solid color-mix(in oklab, var(--border) 80%, transparent);
    background: color-mix(in oklab, var(--muted) 72%, transparent);
    font-family: var(--font-mono);
    font-size: 0.84em;
    line-height: 1.45;
    color: var(--primary-text);
    overflow-wrap: anywhere;
  }

  .tos-prose :global(a) {
    font-weight: 500;
    color: var(--primary-text);
    text-decoration: underline;
    text-decoration-color: color-mix(in oklab, var(--primary-text) 45%, transparent);
    text-underline-offset: 3px;
    overflow-wrap: anywhere;
  }

  .tos-prose :global(a:hover) {
    text-decoration-color: var(--primary-text);
  }

  .tos-prose :global(a:focus-visible) {
    outline: none;
    border-radius: 3px;
    box-shadow: 0 0 0 3px color-mix(in oklab, var(--ring) 45%, transparent);
  }

  .tos-prose :global(blockquote) {
    margin: 0.8em 0;
    padding: 0.55rem 0.85rem;
    border-radius: 10px;
    border: 1px solid var(--border);
    background: color-mix(in oklab, var(--muted) 38%, transparent);
    color: var(--muted-foreground);
    font-size: 0.875rem;
  }

  .tos-prose :global(blockquote > :first-child) {
    margin-top: 0;
  }

  .tos-prose :global(blockquote > :last-child) {
    margin-bottom: 0;
  }

  .tos-prose :global(.tos-table-wrap) {
    margin: 0.85em 0;
    overflow-x: auto;
    border-radius: 10px;
    border: 1px solid var(--border);
    background: color-mix(in oklab, var(--background) 85%, transparent);
  }

  .tos-prose :global(table) {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.835rem;
    line-height: 1.5;
  }

  .tos-prose :global(th),
  .tos-prose :global(td) {
    padding: 0.52rem 0.72rem;
    border-bottom: 1px solid var(--border);
    vertical-align: top;
  }

  .tos-prose :global(th) {
    background: color-mix(in oklab, var(--muted) 55%, transparent);
    font-size: 0.78rem;
    font-weight: 600;
    color: var(--muted-foreground);
    white-space: nowrap;
  }

  .tos-prose :global(tbody tr:last-child td) {
    border-bottom: 0;
  }

  .tos-prose :global(tbody tr:hover td) {
    background: color-mix(in oklab, var(--muted) 25%, transparent);
  }

  .tos-prose :global(.tos-code-wrap) {
    margin: 0.85em 0;
    overflow: hidden;
    border-radius: 10px;
    border: 1px solid var(--border);
    background: var(--background);
  }

  :global(html.dark) .tos-prose :global(.tos-code-wrap) {
    background: #101013;
  }

  .tos-prose :global(.tos-code-head) {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0.35rem 0.75rem;
    border-bottom: 1px solid var(--border);
    background: color-mix(in oklab, var(--muted) 42%, transparent);
    font-size: 0.72rem;
    color: var(--muted-foreground);
  }

  .tos-prose :global(.tos-code-lang) {
    font-family: var(--font-mono);
  }

  .tos-prose :global(.tos-copy-code) {
    min-height: 28px;
    padding: 0.15rem 0.55rem;
    border-radius: 6px;
    border: 1px solid transparent;
    background: transparent;
    color: var(--muted-foreground);
    font-size: 0.72rem;
    font-weight: 500;
    cursor: pointer;
    transition: background 150ms, color 150ms;
  }

  .tos-prose :global(.tos-copy-code:hover) {
    background: var(--accent);
    color: var(--foreground);
  }

  .tos-prose :global(.tos-copy-code.is-copied) {
    color: #16a34a;
  }

  :global(html.dark) .tos-prose :global(.tos-copy-code.is-copied) {
    color: #4ade80;
  }

  .tos-prose :global(.tos-code-wrap pre) {
    margin: 0;
    padding: 0.75rem 0.9rem;
    overflow-x: auto;
    font-family: var(--font-mono);
    font-size: 0.78rem;
    line-height: 1.55;
    color: var(--foreground);
  }

  .tos-prose :global(.tos-code-wrap pre code) {
    display: block;
    padding: 0;
    border: 0;
    background: transparent;
    color: inherit;
    font-size: inherit;
    overflow-wrap: normal;
  }
</style>
