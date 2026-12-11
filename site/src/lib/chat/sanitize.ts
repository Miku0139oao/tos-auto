const ALLOWED_TAGS = new Set([
  'h2',
  'h3',
  'h4',
  'p',
  'br',
  'hr',
  'strong',
  'em',
  'del',
  'code',
  'pre',
  'ul',
  'ol',
  'li',
  'blockquote',
  'table',
  'thead',
  'tbody',
  'tr',
  'th',
  'td',
  'a',
  'span',
  'div',
  'button',
  'svg',
  'path',
  'circle'
]);

const DROP_WITH_CONTENT_TAGS = new Set([
  'script',
  'style',
  'iframe',
  'object',
  'embed',
  'form',
  'input',
  'textarea',
  'select',
  'noscript',
  'template'
]);

const SAFE_SVG_ATTRS = new Set([
  'viewbox',
  'width',
  'height',
  'fill',
  'stroke',
  'stroke-width',
  'stroke-linecap',
  'stroke-linejoin',
  'd',
  'cx',
  'cy',
  'r',
  'aria-hidden',
  'class'
]);

export function escapeHtml(input: string): string {
  return input
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

export function isSafeHttpUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:';
  } catch {
    return false;
  }
}

function sanitizeAttribute(tag: string, name: string, value: string): string | null {
  const lower = name.toLowerCase();
  if (lower.startsWith('on')) return null;

  if (tag === 'a') {
    if (lower === 'href') return isSafeHttpUrl(value) ? value : null;
    if (lower === 'target') return '_blank';
    if (lower === 'rel') return 'noopener noreferrer';
    if (lower === 'class') return value;
    return null;
  }

  if (tag === 'th' || tag === 'td') {
    if (lower === 'style') {
      const match = value.trim().toLowerCase().match(/^text-align:\s*(left|center|right);?$/);
      return match ? `text-align:${match[1]}` : null;
    }
    if (lower === 'class') return value;
    return null;
  }

  if (tag === 'button') {
    if (lower === 'type') return 'button';
    if (lower === 'class' || lower === 'data-copy-code' || lower === 'aria-label') return value;
    return null;
  }

  if (tag === 'ol' && lower === 'start') {
    const clean = value.trim();
    return /^\d+$/.test(clean) ? clean : null;
  }

  if (tag === 'li' && lower === 'value') {
    const clean = value.trim();
    return /^\d+$/.test(clean) ? clean : null;
  }

  if (tag === 'svg' || tag === 'path' || tag === 'circle') {
    return SAFE_SVG_ATTRS.has(lower) ? value : null;
  }

  if (lower === 'class' || lower === 'title' || lower === 'data-lang') {
    return value;
  }
  return null;
}

function sanitizeNode(node: Node, doc: Document): void {
  for (let child = node.firstChild; child !== null; ) {
    const next = child.nextSibling;
    if (child.nodeType === 1) {
      const el = child as Element;
      const tag = el.tagName.toLowerCase();

      if (DROP_WITH_CONTENT_TAGS.has(tag)) {
        node.removeChild(el);
        child = next;
        continue;
      }

      if (!ALLOWED_TAGS.has(tag)) {
        sanitizeNode(el, doc);
        while (el.firstChild) {
          node.insertBefore(el.firstChild, el);
        }
        node.removeChild(el);
        child = next;
        continue;
      }

      for (const attr of Array.from(el.attributes)) {
        const cleanVal = sanitizeAttribute(tag, attr.name, attr.value);
        if (cleanVal === null) {
          el.removeAttribute(attr.name);
        } else if (cleanVal !== attr.value) {
          el.setAttribute(attr.name, cleanVal);
        }
      }

      if (tag === 'a') {
        const href = el.getAttribute('href');
        if (!href || !isSafeHttpUrl(href)) {
          const text = doc.createTextNode(el.textContent ?? '');
          node.replaceChild(text, el);
          child = next;
          continue;
        }
        el.setAttribute('target', '_blank');
        el.setAttribute('rel', 'noopener noreferrer');
      }

      sanitizeNode(el, doc);
    } else if (child.nodeType === 8) {
      node.removeChild(child);
    }
    child = next;
  }
}

/**
 * Fallback tag-whitelist sanitizer when DOMParser is unavailable (e.g. Node SSR).
 * Removes dangerous blocks and strips any non-whitelisted tags or event attributes.
 */
function sanitizeHtmlFallback(html: string): string {
  let out = html.replace(
    /<\s*(script|style|iframe|object|embed|form|noscript|template)\b[^>]*>[\s\S]*?<\s*\/\s*\1\s*>/gi,
    ''
  );
  out = out.replace(/<!--[\s\S]*?-->/g, '');
  return out.replace(/<\/?([a-zA-Z0-9-]+)([^>]*)>/g, (full, rawTag: string, rawAttrs: string) => {
    const tag = rawTag.toLowerCase();
    if (!ALLOWED_TAGS.has(tag)) return '';
    if (full.startsWith('</')) return `</${tag}>`;

    const kept: string[] = [];
    const attrPattern = /([a-zA-Z0-9:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g;
    for (const match of rawAttrs.matchAll(attrPattern)) {
      const name = match[1];
      const val = match[2] ?? match[3] ?? match[4] ?? '';
      const clean = sanitizeAttribute(tag, name, val);
      if (clean !== null) {
        kept.push(`${name.toLowerCase()}="${escapeHtml(clean)}"`);
      }
    }
    if (tag === 'a') {
      const hasSafeHref = kept.some((a) => a.startsWith('href='));
      if (!hasSafeHref) return '';
      if (!kept.some((a) => a.startsWith('target='))) kept.push('target="_blank"');
      if (!kept.some((a) => a.startsWith('rel='))) kept.push('rel="noopener noreferrer"');
    }
    const selfClose = tag === 'br' || tag === 'hr' ? '' : '';
    return `<${tag}${kept.length ? ' ' + kept.join(' ') : ''}${selfClose}>`;
  });
}

/**
 * Strict HTML whitelist sanitizer for untrusted model markdown output.
 */
export function sanitizeHtml(html: string): string {
  if (typeof DOMParser !== 'undefined') {
    const doc = new DOMParser().parseFromString(`<body>${html}</body>`, 'text/html');
    sanitizeNode(doc.body, doc);
    return doc.body.innerHTML;
  }
  return sanitizeHtmlFallback(html);
}

/**
 * Parse and sanitize HTML into an inert DocumentFragment owned by targetDoc.
 */
export function sanitizeToFragment(html: string, targetDoc: Document): DocumentFragment {
  const frag = targetDoc.createDocumentFragment();
  if (typeof DOMParser !== 'undefined') {
    const doc = new DOMParser().parseFromString(`<body>${html}</body>`, 'text/html');
    sanitizeNode(doc.body, doc);
    for (const child of Array.from(doc.body.childNodes)) {
      frag.appendChild(targetDoc.importNode(child, true));
    }
    return frag;
  }
  frag.textContent = html.replace(/<[^>]*>/g, '');
  return frag;
}
