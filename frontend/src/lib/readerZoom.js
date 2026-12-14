// Relative units follow the root font size. Publisher styles and inline text
// with absolute sizes need the same multiplier, applied once per document.
const baseSizes = new WeakMap();

function scaleAbsoluteSize(style) {
  const size = style?.fontSize;
  if (/^[\d.]+(px|pt|pc|in|cm|mm|q)$/i.test(size)) {
    style.setProperty('font-size', `calc(${size} * var(--book-scale, 1))`, style.getPropertyPriority('font-size'));
  }
}

function prepareRules(rules) {
  for (const rule of rules) {
    scaleAbsoluteSize(rule.style);
    if (rule.cssRules) prepareRules(rule.cssRules);
  }
}

export function zoomText(doc, percent) {
  if (!doc?.body || !doc.defaultView) return;
  const root = doc.documentElement;
  if (!baseSizes.has(doc)) {
    if (percent === 100) return;
    baseSizes.set(doc, parseFloat(doc.defaultView.getComputedStyle(root).fontSize));
    for (const sheet of doc.styleSheets) {
      try { prepareRules(sheet.cssRules); }
      catch (error) { if (error.name !== 'SecurityError') throw error; }
    }
    for (const element of doc.querySelectorAll('[style]')) scaleAbsoluteSize(element.style);
  }
  const scale = percent / 100;
  root.style.setProperty('--book-scale', scale);
  root.style.setProperty('font-size', `${baseSizes.get(doc) * scale}px`, 'important');
}
