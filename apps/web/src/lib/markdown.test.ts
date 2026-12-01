import { describe, expect, it } from 'vitest';
import { renderMarkdown } from './markdown';

describe('renderMarkdown', () => {
  it('renders a details container as a collapsed block with Markdown inside', () => {
    const html = renderMarkdown('::: details 提示一：看 `w(i)`\n先测量，再修改。\n\n- 第一步\n:::\n');
    const root = document.createElement('div');
    root.innerHTML = html;
    const details = root.querySelector('details');
    expect(details).not.toBeNull();
    expect(details?.open).toBe(false);
    expect(details?.querySelector('summary')?.innerHTML).toBe('提示一：看 <code>w(i)</code>');
    expect(details?.querySelector('p')?.textContent).toBe('先测量，再修改。');
    expect(details?.querySelector('li')?.textContent).toBe('第一步');
  });

  it('escapes HTML in the title and the body', () => {
    const html = renderMarkdown('::: details <img src=x onerror=alert(1)>\n<script>alert(1)</script>\n:::\n');
    expect(html).not.toContain('<img');
    expect(html).not.toContain('<script');
    expect(html).toContain('&lt;img src=x onerror=alert(1)&gt;');
  });

  it('leaves other ::: lines as plain text', () => {
    const html = renderMarkdown('::: warning\ntext\n:::\n');
    expect(html).not.toContain('<details');
    expect(html).toContain('::: warning');
  });
});
