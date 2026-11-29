import { marked } from 'marked';
import DOMPurify from 'dompurify';

export function renderMarkdown(text) {
  const html = marked.parse(text, { gfm: true, breaks: false });
  return DOMPurify.sanitize(html, { USE_PROFILES: { html: true } });
}
