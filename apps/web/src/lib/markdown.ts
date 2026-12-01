import MarkdownIt, { type Token } from 'markdown-it';
import container from 'markdown-it-container';

/**
 * Lab and problem descriptions are authored by staff but rendered with
 * v-html, so raw HTML is disabled: tags in the source come out as text and
 * cannot inject markup or scripts. markdown-it also refuses javascript: and
 * similar link targets on its own.
 */
const markdown = new MarkdownIt({ html: false, linkify: true });

/**
 * `::: details Title` … `:::` renders as a collapsed <details> block, so
 * hints in a problem statement can stay folded until the reader opens them.
 * The title goes through renderInline, which escapes HTML like the body.
 */
markdown.use(container, 'details', {
  validate: (params: string) => /^details\s+\S/.test(params.trim()),
  render: (tokens: Token[], idx: number) => {
    const token = tokens[idx];
    if (token.nesting === 1) {
      const title = token.info.trim().slice('details'.length).trim();
      return `<details><summary>${markdown.renderInline(title)}</summary>\n`;
    }
    return '</details>\n';
  }
});

export function renderMarkdown(source: string) {
  return markdown.render(source);
}
