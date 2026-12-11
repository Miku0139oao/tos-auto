import { escapeHtml, isSafeHttpUrl, sanitizeHtml, sanitizeToFragment } from './sanitize.js';

export interface PartitionedReply {
  processText: string;
  answerText: string;
  hasPartial: boolean;
  processItems: number;
}

const CHECK_SVG =
  '<svg class="tos-check-svg" viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3.5 8.5 6.5 11.5 12.5 4.5"/></svg>';
const PENDING_SVG =
  '<svg class="tos-check-svg" viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" stroke-width="1.75" aria-hidden="true"><circle cx="8" cy="8" r="5"/></svg>';

const PARTIAL_BADGE_HTML =
  '<span class="tos-partial-badge" title="部分工具或資料尚未查完，此段為階段性輸出">未完成</span>';

/**
 * Normalize dense inline bullet runs emitted inside progress/process blocks
 * (e.g. "**(1) 已完成** - 已確認...。- 已查到...") into clean Markdown lists.
 */
function normalizeProcessBlock(block: string): string {
  let out = block.replace(
    /^(\*\*\(\d+\)[^*\n]+\*\*|\(\d+\)\s*(?:已完成|未完成|進行中)|(?:已完成|未完成|進行中)[：:])\s*[-–—]\s+/m,
    '$1\n- '
  );
  out = out.replace(
    /([。；.!？?])\s*[-–—]\s+(?=(?:\[partial\]|已|未|正|查|核|需|待|確|\*\*))/gi,
    '$1\n- '
  );
  return out;
}

function isExplicitProcessBlock(trimmed: string): boolean {
  if (/^\[partial\]\s*(?:\*\*)?(?:\(\d+\)\s*)?(?:已完成|未完成|進行中|查證|確認|思考過程|推理過程|待補)/i.test(trimmed)) {
    return true;
  }
  if (/^(?:\*\*)?\(\d+\)\s*(?:已完成|未完成|進行中|查證|確認)/.test(trimmed)) return true;
  if (/^(?:#{1,4}\s*)?(?:思考過程|查證過程|推理過程|進度紀錄|未完成事項|已完成事項)[：:]?$/m.test(trimmed.split('\n')[0])) {
    return true;
  }
  const lines = trimmed.split('\n').filter((l) => l.trim());
  if (lines.length > 0 && lines.every((l) => /^[-*+]\s+\[[ xX]\]\s+/.test(l.trim()))) {
    return true;
  }
  return false;
}

/**
 * Split an assistant message into optional process/thinking blocks vs the main answer.
 * Never hides the entire message: if no non-process answer exists, keeps everything in answerText.
 */
export function partitionAssistantContent(raw: string): PartitionedReply {
  const source = raw.replace(/\r\n?/g, '\n').trim();
  if (!source) {
    return { processText: '', answerText: '', hasPartial: false, processItems: 0 };
  }

  const hasPartial = /\[partial\]/i.test(source);

  // Split by fenced code blocks so code examples are never reclassified as process blocks.
  const segments = source.split(/(```[\s\S]*?```)/g);
  const rawBlocks: string[] = [];
  for (const seg of segments) {
    if (!seg) continue;
    if (seg.startsWith('```')) {
      rawBlocks.push(seg);
    } else {
      for (const piece of seg.split(/\n{2,}/)) {
        const trimmed = piece.trim();
        if (trimmed) rawBlocks.push(trimmed);
      }
    }
  }

  const processBlocks: string[] = [];
  const answerBlocks: string[] = [];

  for (const block of rawBlocks) {
    if (block.startsWith('```')) {
      answerBlocks.push(block);
      continue;
    }
    if (isExplicitProcessBlock(block)) {
      processBlocks.push(normalizeProcessBlock(block));
    } else {
      answerBlocks.push(block);
    }
  }

  // Fallback guard: never conceal the entire reply if there is no distinct main answer.
  if (answerBlocks.length === 0) {
    return {
      processText: '',
      answerText: processBlocks.join('\n\n'),
      hasPartial,
      processItems: 0
    };
  }

  const processText = processBlocks.join('\n\n');
  let processItems = 0;
  for (const line of processText.split('\n')) {
    if (/^\s*([-*+•]|\d+\.)\s+/.test(line)) processItems++;
  }
  if (processText && processItems === 0) processItems = processBlocks.length;

  return {
    processText,
    answerText: answerBlocks.join('\n\n'),
    hasPartial,
    processItems
  };
}

function formatPlainWithInlineMarkup(escaped: string): string {
  // Replace [partial] outside code spans with an inline badge.
  let out = escaped.replace(/\[partial\]/gi, PARTIAL_BADGE_HTML);
  // Bold (**...**)
  out = out.replace(/\*\*([^*\n]+?)\*\*/g, '<strong>$1</strong>');
  // Strikethrough (~~...~~)
  out = out.replace(/~~([^~\n]+?)~~/g, '<del>$1</del>');
  // Italic (*...*) — require non-space edges to avoid matching math expressions like 2 * 3
  out = out.replace(/(^|[^\w*])\*([^\s*\n](?:[^*\n]*[^\s*\n])?)\*(?=[^\w*]|$)/g, '$1<em>$2</em>');
  return out;
}

function renderNonCodeInline(text: string): string {
  const tokenPattern = /(\[[^\]\n]+\]\((https?:\/\/[^\s)]+|[^)\s]+)\)|https?:\/\/[^\s<>()]+)/g;
  let result = '';
  let lastIndex = 0;

  for (const match of text.matchAll(tokenPattern)) {
    const idx = match.index ?? 0;
    if (idx > lastIndex) {
      result += formatPlainWithInlineMarkup(escapeHtml(text.slice(lastIndex, idx)));
    }
    const token = match[0];
    if (token.startsWith('[')) {
      const splitAt = token.indexOf('](');
      const label = token.slice(1, splitAt);
      const href = token.slice(splitAt + 2, -1);
      if (isSafeHttpUrl(href)) {
        const cleanLabel = formatPlainWithInlineMarkup(escapeHtml(label));
        result += `<a href="${escapeHtml(href)}" target="_blank" rel="noopener noreferrer">${cleanLabel}</a>`;
      } else {
        result += formatPlainWithInlineMarkup(escapeHtml(token));
      }
    } else {
      const cleaned = token.replace(/[.,;:!?。，；：！？]+$/, '');
      const trailing = token.slice(cleaned.length);
      if (isSafeHttpUrl(cleaned)) {
        const safeUrl = escapeHtml(cleaned);
        result += `<a href="${safeUrl}" target="_blank" rel="noopener noreferrer">${safeUrl}</a>`;
        if (trailing) result += formatPlainWithInlineMarkup(escapeHtml(trailing));
      } else {
        result += formatPlainWithInlineMarkup(escapeHtml(token));
      }
    }
    lastIndex = idx + token.length;
  }

  if (lastIndex < text.length) {
    result += formatPlainWithInlineMarkup(escapeHtml(text.slice(lastIndex)));
  }
  return result;
}

export function renderInline(text: string): string {
  // Isolate inline backtick code spans first so contents are never parsed as Markdown or HTML.
  const parts = text.split(/(`[^`\n]+`)/g);
  let out = '';
  for (const part of parts) {
    if (!part) continue;
    if (part.startsWith('`') && part.endsWith('`') && part.length >= 2) {
      out += `<code>${escapeHtml(part.slice(1, -1))}</code>`;
    } else {
      out += renderNonCodeInline(part);
    }
  }
  return out;
}

function splitTableRow(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '');
  const cells: string[] = [];
  let current = '';
  let inCode = false;

  for (let i = 0; i < trimmed.length; i++) {
    const ch = trimmed[i];
    if (ch === '`') {
      inCode = !inCode;
      current += ch;
    } else if (ch === '|' && !inCode) {
      cells.push(current.trim());
      current = '';
    } else {
      current += ch;
    }
  }
  cells.push(current.trim());
  return cells;
}

function parseTableAlignments(line: string): Array<'left' | 'center' | 'right'> | null {
  if (!line.includes('|')) return null;
  const cells = splitTableRow(line);
  if (cells.length === 0) return null;
  const aligns: Array<'left' | 'center' | 'right'> = [];
  for (const cell of cells) {
    if (!/^:?-{2,}:?$/.test(cell)) return null;
    if (cell.startsWith(':') && cell.endsWith(':')) aligns.push('center');
    else if (cell.endsWith(':')) aligns.push('right');
    else aligns.push('left');
  }
  return aligns;
}

function classifyListItem(
  content: string,
  processContext: boolean
): { kind: 'done' | 'pending' | 'plain'; body: string } {
  const taskDone = content.match(/^\[[xX]\]\s+(.*)$/);
  if (taskDone) return { kind: 'done', body: taskDone[1] };

  const taskPending = content.match(/^\[\s\]\s+(.*)$/);
  if (taskPending) return { kind: 'pending', body: taskPending[1] };

  if (processContext) {
    if (/^\[partial\]/i.test(content)) {
      return { kind: 'pending', body: content };
    }
    if (/^(?:已確認|已查到|已完成|已取得|已驗證|已比對|已核對|已補齊)/.test(content)) {
      return { kind: 'done', body: content };
    }
    return { kind: 'pending', body: content };
  }
  return { kind: 'plain', body: content };
}

function renderBlocks(source: string, processContext: boolean): string {
  const lines = source.replace(/\r\n?/g, '\n').split('\n');
  let html = '';
  let i = 0;
  let inCompletedSection = processContext;

  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();

    if (!trimmed) {
      i++;
      continue;
    }

    // Fenced code block
    if (trimmed.startsWith('```')) {
      const lang = trimmed.slice(3).trim() || 'text';
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith('```')) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      html += `<div class="tos-code-wrap"><div class="tos-code-head"><span class="tos-code-lang">${escapeHtml(
        lang
      )}</span><button type="button" class="tos-copy-code" data-copy-code aria-label="複製程式碼區塊">複製</button></div><pre><code>${escapeHtml(
        codeLines.join('\n')
      )}</code></pre></div>`;
      continue;
    }

    // Horizontal rule
    if (/^([-*_])(?:\s*\1){2,}$/.test(trimmed)) {
      html += '<hr>';
      i++;
      continue;
    }

    // Heading (# .. ####)
    const headingMatch = trimmed.match(/^(#{1,4})\s+(.+)$/);
    if (headingMatch) {
      const level = headingMatch[1].length;
      const tag = level === 1 ? 'h2' : level === 2 ? 'h3' : 'h4';
      const cls = level === 1 ? 'tos-md-h1' : level === 2 ? 'tos-md-h2' : 'tos-md-h3';
      const headingBody = headingMatch[2];
      inCompletedSection = processContext || /(?:已完成|進度|待確認|思考過程|查證)/.test(headingBody);
      html += `<${tag} class="${cls}">${renderInline(headingBody)}</${tag}>`;
      i++;
      continue;
    }

    // GFM Table
    if (trimmed.includes('|') && i + 1 < lines.length) {
      const alignments = parseTableAlignments(lines[i + 1].trim());
      if (alignments) {
        const headers = splitTableRow(trimmed);
        i += 2;
        const rows: string[][] = [];
        while (i < lines.length && lines[i].trim().includes('|') && lines[i].trim() !== '') {
          rows.push(splitTableRow(lines[i].trim()));
          i++;
        }
        html += '<div class="tos-table-wrap"><table><thead><tr>';
        for (let col = 0; col < headers.length; col++) {
          const align = alignments[col] ?? 'left';
          html += `<th style="text-align:${align}">${renderInline(headers[col] ?? '')}</th>`;
        }
        html += '</tr></thead>';
        if (rows.length) {
          html += '<tbody>';
          for (const row of rows) {
            html += '<tr>';
            for (let col = 0; col < headers.length; col++) {
              const align = alignments[col] ?? 'left';
              html += `<td style="text-align:${align}">${renderInline(row[col] ?? '')}</td>`;
            }
            html += '</tr>';
          }
          html += '</tbody>';
        }
        html += '</table></div>';
        continue;
      }
    }

    // Blockquote
    if (trimmed.startsWith('>')) {
      const quoteLines: string[] = [];
      while (i < lines.length && lines[i].trim().startsWith('>')) {
        quoteLines.push(lines[i].trim().replace(/^>\s?/, ''));
        i++;
      }
      html += `<blockquote>${renderBlocks(quoteLines.join('\n'), false)}</blockquote>`;
      continue;
    }

    // Ordered or Unordered List (including GFM task checklists)
    const isUnordered = /^[-*+•]\s+/.test(trimmed);
    const orderedStartMatch = trimmed.match(/^(\d+)\.\s+/);
    const isOrdered = Boolean(orderedStartMatch);
    if (isUnordered || isOrdered) {
      const ordered = isOrdered;
      const startNum = orderedStartMatch ? Number.parseInt(orderedStartMatch[1], 10) : 1;
      const itemRegex = ordered ? /^(\d+)\.\s+(.*)$/ : /^[-*+•]\s+(.*)$/;
      const items: Array<{ kind: 'done' | 'pending' | 'plain'; body: string; num?: number }> = [];
      while (i < lines.length) {
        let current = lines[i].trim();
        if (!current && i + 1 < lines.length && itemRegex.test(lines[i + 1].trim())) {
          // Loose list: skip single blank line between consecutive items of the same list.
          i++;
          current = lines[i].trim();
        }
        const match = current.match(itemRegex);
        if (!match) break;
        const body = ordered ? match[2] : match[1];
        const parsed = classifyListItem(body, inCompletedSection);
        items.push(
          ordered ? { ...parsed, num: Number.parseInt(match[1], 10) } : parsed
        );
        i++;
      }
      const hasChecklist = !ordered && items.some((it) => it.kind !== 'plain');
      const tag = ordered ? 'ol' : 'ul';
      const listCls = hasChecklist ? ' class="tos-checklist"' : '';
      const startAttr = ordered && startNum !== 1 ? ` start="${startNum}"` : '';
      html += `<${tag}${listCls}${startAttr}>`;
      for (let idx = 0; idx < items.length; idx++) {
        const item = items[idx];
        const expected = startNum + idx;
        const valueAttr =
          ordered && typeof item.num === 'number' && item.num !== expected ? ` value="${item.num}"` : '';
        if (hasChecklist && item.kind === 'done') {
          html += `<li class="tos-check-item is-done">${CHECK_SVG}<span>${renderInline(item.body)}</span></li>`;
        } else if (hasChecklist && item.kind === 'pending') {
          html += `<li class="tos-check-item is-pending">${PENDING_SVG}<span>${renderInline(item.body)}</span></li>`;
        } else {
          html += `<li${valueAttr}>${renderInline(item.body)}</li>`;
        }
      }
      html += `</${tag}>`;
      continue;
    }

    // Paragraph (stop at next block boundary)
    const paraLines: string[] = [];
    while (i < lines.length) {
      const cur = lines[i];
      const curTrim = cur.trim();
      if (
        !curTrim ||
        curTrim.startsWith('```') ||
        /^([-*_])(?:\s*\1){2,}$/.test(curTrim) ||
        /^#{1,4}\s+/.test(curTrim) ||
        curTrim.startsWith('>') ||
        /^[-*+•]\s+/.test(curTrim) ||
        /^\d+\.\s+/.test(curTrim)
      ) {
        break;
      }
      if (curTrim.includes('|') && i + 1 < lines.length && parseTableAlignments(lines[i + 1].trim())) {
        break;
      }
      paraLines.push(curTrim);
      i++;
    }

    const joined = paraLines.join('\n');
    inCompletedSection =
      processContext || /^(?:\*\*)?\(\d+\)\s*(?:已完成|未完成|進行中)/.test(joined.trim());
    const pCls = /^\[partial\]/i.test(joined.trim())
      ? ' class="tos-partial-line"'
      : /^(?:\*\*)?\(\d+\)\s*(?:已完成|未完成|進行中)/.test(joined.trim())
        ? ' class="tos-process-heading"'
        : '';
    html += `<p${pCls}>${paraLines.map((l) => renderInline(l)).join('<br>')}</p>`;
  }

  return html;
}

/**
 * Render untrusted assistant Markdown into strict whitelist-sanitized HTML.
 */
export function renderSafeMarkdown(source: string, options?: { processMode?: boolean }): string {
  const html = renderBlocks(source, Boolean(options?.processMode));
  return sanitizeHtml(html);
}

/**
 * Render untrusted assistant Markdown directly into a sanitized DocumentFragment.
 */
export function renderSafeFragment(
  source: string,
  options: { processMode?: boolean },
  targetDoc: Document
): DocumentFragment {
  const html = renderBlocks(source, Boolean(options?.processMode));
  return sanitizeToFragment(html, targetDoc);
}

/** Build a starter JSON object from a tool's JSON Schema parameters. */
export function buildArgsTemplate(parameters: unknown): string {
  if (!parameters || typeof parameters !== 'object') return '{}';
  const schema = parameters as {
    properties?: Record<string, { type?: string | string[]; default?: unknown; enum?: unknown[] }>;
    required?: string[];
  };
  if (!schema.properties || typeof schema.properties !== 'object') return '{}';

  const requiredSet = new Set(Array.isArray(schema.required) ? schema.required : []);
  const entries = Object.entries(schema.properties);
  const picked = requiredSet.size > 0 ? entries.filter(([key]) => requiredSet.has(key)) : entries.slice(0, 3);
  const sample: Record<string, unknown> = {};

  for (const [key, prop] of picked) {
    if (!prop || typeof prop !== 'object') {
      sample[key] = '';
      continue;
    }
    if (prop.default !== undefined) {
      sample[key] = prop.default;
      continue;
    }
    if (Array.isArray(prop.enum) && prop.enum.length > 0) {
      sample[key] = prop.enum[0];
      continue;
    }
    const rawType = Array.isArray(prop.type) ? prop.type[0] : prop.type;
    switch (rawType) {
      case 'integer':
      case 'number':
        sample[key] = 0;
        break;
      case 'boolean':
        sample[key] = false;
        break;
      case 'array':
        sample[key] = [];
        break;
      case 'object':
        sample[key] = {};
        break;
      default:
        sample[key] = '';
    }
  }

  return JSON.stringify(sample, null, 2);
}
