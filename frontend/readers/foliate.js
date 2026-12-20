import './node_modules/foliate-js/view.js';

// Foliate renders book markup in a same-origin iframe. Allow the embedded
// images, fonts and styles it resolves to blob URLs, but no book scripts.
const policy = "default-src 'none'; img-src blob: data:; style-src blob: 'unsafe-inline'; font-src blob: data:; media-src blob:; base-uri 'none'; form-action 'none'";

function prepareChapter(section, signal) {
  const load = section.load;
  let url;
  section.load = async () => {
    if (url) return url;
    const response = await fetch(await load(), { signal });
    const type = response.headers.get('Content-Type')?.split(';')[0] === 'application/xhtml+xml'
      ? 'application/xhtml+xml' : 'text/html';
    const doc = new DOMParser().parseFromString(await response.text(), type);
    signal.throwIfAborted();
    for (const element of doc.querySelectorAll('script, iframe, object, embed, base, meta[http-equiv]')) element.remove();
    const meta = doc.createElement('meta');
    meta.httpEquiv = 'Content-Security-Policy';
    meta.content = policy;
    const head = doc.head || doc.createElement('head');
    if (!doc.head) doc.documentElement.prepend(head);
    head.prepend(meta);
    url = URL.createObjectURL(new Blob([new XMLSerializer().serializeToString(doc)], { type }));
    return url;
  };
  section.unload = () => {
    if (url) URL.revokeObjectURL(url);
    url = undefined;
  };
}

export async function openFoliate(host, response, start = 0, onRelocate, onError, signal, format, applyZoom, cfi) {
  const blob = await response.blob();
  signal.throwIfAborted();
  const file = new File([blob], `book.${format}`, { type: blob.type });
  const view = document.createElement('foliate-view');
  view.style.cssText = 'display:block;width:100%;height:100%;';
  host.replaceChildren(view);
  const applyTheme = () => {
    const style = getComputedStyle(host);
    const color = name => style.getPropertyValue(name).trim();
    view.renderer.setStyles(`
      :root { --theme-bg-color: ${color('--panel')}; }
      html, body {
        background-color: ${color('--panel')} !important;
        color: ${color('--ink')} !important;
      }
      body { line-height: 1.65; }
      a:link, a:visited { color: ${color('--accent')} !important; }
    `);
  };
  const themeObserver = new MutationObserver(applyTheme);
  function destroy() {
    themeObserver.disconnect();
    // The paginator can only be closed once its first frame exists.
    if (view.renderer?.getContents().length) view.close();
    view.book?.destroy?.();
    view.remove();
  }
  view.addEventListener('relocate', ({ detail: { section, fraction, cfi } }) => {
    if (signal.aborted || !section) return;
    // The paginator briefly enters a blank column when crossing sections.
    const { page, pages } = view.renderer;
    if (!view.isFixedLayout && (page < 1 || page >= pages - 1)) return;
    onRelocate?.(section.current, section.total, fraction, cfi);
  });
  view.addEventListener('external-link', event => {
    if (!/^https?:\/\//i.test(event.detail.href)) event.preventDefault();
  });
  try {
    await view.open(file);
    signal.throwIfAborted();
    const { sections } = view.book;
    if (!sections.some(s => s.load && s.linear !== 'no')) throw new Error('No readable sections');
    host.classList.toggle('fixed-pages', view.isFixedLayout);
    if (!view.isFixedLayout) {
      view.addEventListener('load', ({ detail }) => applyZoom(detail.doc));
      for (const section of sections) {
        if (section.load) prepareChapter(section, signal);
      }
      const { renderer } = view;
      // Foliate's ResizeObserver may fire before the new iframe has a body.
      const render = renderer.render.bind(renderer);
      renderer.render = () => {
        if (renderer.getContents()[0]?.doc?.body) render();
      };
      renderer.setAttribute('flow', 'paginated');
      applyTheme();
      themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
    }
    // open() only prepares the renderer. init() displays the first readable
    // section, or restores a numeric section index from the previous visit.
    try {
      await view.init({ lastLocation: cfi || (sections[start]?.load ? start : undefined) });
    } catch(error) {
      if(!cfi || signal.aborted)throw error;
      host.dispatchEvent(new CustomEvent('wb:locatorFallback',{bubbles:true}));
      await view.goTo(sections[start]?.load ? start : 0);
    }
    signal.throwIfAborted();
    if (!view.renderer.getContents().length) throw new Error('No chapter rendered');
    let entries = 0;
    async function outline(items, depth = 0) {
      const result = [];
      for (const { label, href, subitems } of items || []) {
        if (++entries > 5000 || depth > 12) break;
        signal.throwIfAborted();
        const index = href ? (await view.resolveNavigation(href))?.index : undefined;
        result.push({ title: label, index, target: index == null ? undefined : href, children: await outline(subitems, depth + 1) });
      }
      return result;
    }
    return {
      outline: () => { entries = 0; return outline(view.book.toc); },
      goOutline: target => view.goTo(target).catch(onError),
      titles: sections.map((s,i)=>s.label || '第 '+(i+1)+(format==='cbz'?' 页':' 章')),
      sectionText: view.isFixedLayout ? undefined : async index=>{
        const doc=await sections[index]?.createDocument?.();signal.throwIfAborted();
        if(!doc)return '';
        doc.querySelectorAll('script,style,noscript').forEach(el=>el.remove());
        return (doc.body||doc.documentElement).textContent;
      },
      locate: (index,range)=>view.goTo(view.getCFI(index,range)),
      frame: index => view.renderer.getContents().find(c=>c.index===index)?.doc,
      relayout() {
        if (view.isFixedLayout) return;
        for (const { doc } of view.renderer.getContents()) applyZoom(doc);
        view.renderer.render();
      },
      turn: forward => (forward ? view.next() : view.prev()).catch(onError),
      go: async index => {
        if (sections[index]?.load && !await view.goTo(index)) onError?.();
      },
      destroy,
    };
  } catch (error) {
    destroy();
    signal.throwIfAborted();
    throw new Error(`${format.toUpperCase()} 无法预览，请检查文件是否损坏或受加密保护。`, { cause: error });
  }
}
