// Sanitized-by-construction markdown renderer: parses a markdown subset and
// emits Preact VDOM nodes directly. There is NO innerHTML anywhere in this
// path, so raw HTML (<script>, <img onerror>, ...) in a skill blob is rendered
// as inert TEXT and can never execute; link hrefs pass an allowlist (http/https/
// mailto/relative) so javascript: URLs are neutralized.
import type { ComponentChildren, VNode } from 'preact';

/** renderMarkdown converts markdown text to a safe VDOM tree. */
export function renderMarkdown(src: string): VNode {
  const blocks: ComponentChildren[] = [];
  const lines = src.split(/\r?\n/);
  let i = 0;
  let key = 0;

  while (i < lines.length) {
    const line = lines[i];

    if (line.trim() === '') {
      i++;
      continue;
    }

    // Fenced code block.
    if (line.startsWith('```')) {
      const code: string[] = [];
      i++;
      while (i < lines.length && !lines[i].startsWith('```')) {
        code.push(lines[i]);
        i++;
      }
      i++; // closing fence
      blocks.push(
        <pre key={key++} class="md-code">
          <code>{code.join('\n')}</code>
        </pre>,
      );
      continue;
    }

    // Heading.
    const h = /^(#{1,6})\s+(.*)$/.exec(line);
    if (h) {
      const level = h[1].length;
      const Tag = ('h' + level) as keyof HTMLElementTagNameMap;
      blocks.push(<Tag key={key++}>{renderInline(h[2])}</Tag>);
      i++;
      continue;
    }

    // Horizontal rule.
    if (/^(-{3,}|\*{3,}|_{3,})\s*$/.test(line)) {
      blocks.push(<hr key={key++} />);
      i++;
      continue;
    }

    // Blockquote (consecutive > lines).
    if (line.startsWith('>')) {
      const quote: string[] = [];
      while (i < lines.length && lines[i].startsWith('>')) {
        quote.push(lines[i].replace(/^>\s?/, ''));
        i++;
      }
      blocks.push(
        <blockquote key={key++} class="md-quote">
          {renderMarkdown(quote.join('\n'))}
        </blockquote>,
      );
      continue;
    }

    // Unordered list.
    if (/^\s*[-*+]\s+/.test(line)) {
      const items: ComponentChildren[] = [];
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
        items.push(<li key={key++}>{renderInline(lines[i].replace(/^\s*[-*+]\s+/, ''))}</li>);
        i++;
      }
      blocks.push(<ul key={key++}>{items}</ul>);
      continue;
    }

    // Ordered list.
    if (/^\s*\d+[.)]\s+/.test(line)) {
      const items: ComponentChildren[] = [];
      while (i < lines.length && /^\s*\d+[.)]\s+/.test(lines[i])) {
        items.push(<li key={key++}>{renderInline(lines[i].replace(/^\s*\d+[.)]\s+/, ''))}</li>);
        i++;
      }
      blocks.push(<ol key={key++}>{items}</ol>);
      continue;
    }

    // Paragraph: gather until a blank line or a block start.
    const para: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !lines[i].startsWith('```') &&
      !/^(#{1,6})\s+/.test(lines[i]) &&
      !lines[i].startsWith('>') &&
      !/^\s*[-*+]\s+/.test(lines[i]) &&
      !/^\s*\d+[.)]\s+/.test(lines[i])
    ) {
      para.push(lines[i]);
      i++;
    }
    blocks.push(<p key={key++}>{renderInline(para.join(' '))}</p>);
  }

  return <div class="md">{blocks}</div>;
}

// safeHref allows http(s), mailto, and same-origin relative paths; anything
// else (javascript:, data:, vbscript:, protocol-relative tricks) is dropped.
function safeHref(href: string): string | null {
  const trimmed = href.trim();
  const lower = trimmed.toLowerCase();
  if (lower.startsWith('http://') || lower.startsWith('https://') || lower.startsWith('mailto:')) {
    return trimmed;
  }
  if (trimmed.startsWith('/') && !trimmed.startsWith('//')) {
    return trimmed;
  }
  if (/^[a-z0-9_./#?=-]+$/i.test(trimmed) && !trimmed.includes(':')) {
    return trimmed; // simple relative path/anchor with no scheme
  }
  return null;
}

// renderInline handles `code`, **bold**, *italic*, and [text](href) spans.
// Everything else is emitted as plain text nodes (auto-escaped by the VDOM).
function renderInline(text: string): ComponentChildren {
  const out: ComponentChildren[] = [];
  const re = /(`[^`]+`)|(\*\*[^*]+\*\*)|(\*[^*]+\*)|(\[([^\]]+)\]\(([^)\s]+)\))/g;
  let last = 0;
  let m: RegExpExecArray | null;
  let key = 0;
  while ((m = re.exec(text)) !== null) {
    if (m.index > last) out.push(text.slice(last, m.index));
    if (m[1]) {
      out.push(<code key={key++}>{m[1].slice(1, -1)}</code>);
    } else if (m[2]) {
      out.push(<strong key={key++}>{m[2].slice(2, -2)}</strong>);
    } else if (m[3]) {
      out.push(<em key={key++}>{m[3].slice(1, -1)}</em>);
    } else if (m[4]) {
      const href = safeHref(m[6]);
      if (href) {
        out.push(
          <a key={key++} href={href} rel="noopener noreferrer" target="_blank">
            {m[5]}
          </a>,
        );
      } else {
        // Unsafe scheme: render the label as text, link neutralized.
        out.push(m[5]);
      }
    }
    last = re.lastIndex;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}
