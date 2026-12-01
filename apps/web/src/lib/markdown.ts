import MarkdownIt from 'markdown-it';

/**
 * Lab and problem descriptions are authored by staff but rendered with
 * v-html, so raw HTML is disabled: tags in the source come out as text and
 * cannot inject markup or scripts. markdown-it also refuses javascript: and
 * similar link targets on its own.
 */
const markdown = new MarkdownIt({ html: false, linkify: true });

export function renderMarkdown(source: string) {
  return markdown.render(source);
}
