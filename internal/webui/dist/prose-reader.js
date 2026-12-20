import {
  createArchiveFromJszip, createArchiveFromText, createReader, defer, filter,
  firstValueFrom, generateManifestFromArchive, generateResourceFromArchive, JSZip, purify, timeout,
} from './vendor/readers/prose.js';

const policy = "default-src 'none'; img-src blob: data:; style-src blob: 'unsafe-inline'; font-src blob: data:; media-src blob:; base-uri 'none'; form-action 'none'";

function ensureRandomUUID() {
  // Prose Reader needs UUIDs even when the server is accessed over plain HTTP.
  if (typeof crypto.randomUUID === 'function') return;
  Object.defineProperty(crypto, 'randomUUID', {
    configurable: true,
    writable: true,
    value() {
      const bytes = crypto.getRandomValues(new Uint8Array(16));
      bytes[6] = (bytes[6] & 0x0f) | 0x40;
      bytes[8] = (bytes[8] & 0x3f) | 0x80;
      const hex = Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('');
      return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join('-');
    },
  });
}

async function chapterHTML(body, kind) {
  const text = typeof body === 'string' ? body : await body.text();
  const parser = new DOMParser();
  // Use HTML parsing for chapters that rely on named entities such as &nbsp;.
  const doc = parser.parseFromString(kind === 'text/plain' ? '<pre></pre>' : text, 'text/html');
  if (kind === 'text/plain') {
    const pre = doc.querySelector('pre');
    pre.style.cssText = 'white-space:pre-wrap;overflow-wrap:anywhere;margin:0;font:1.125em/1.85 Georgia,"Songti SC","Noto Serif CJK SC","Source Han Serif SC",serif';
    pre.textContent = text;
  }
  for (const link of doc.querySelectorAll('link')) {
    if (link.getAttribute('rel')?.toLowerCase() !== 'stylesheet') link.remove();
  }
  purify.sanitize(doc.documentElement, {
    IN_PLACE: true,
    WHOLE_DOCUMENT: true,
    ADD_TAGS: ['link'],
    FORBID_TAGS: ['script', 'iframe', 'frame', 'object', 'embed', 'base', 'form', 'foreignObject'],
  });
  for (const meta of doc.querySelectorAll('meta[http-equiv]')) meta.remove();
  const csp = doc.createElement('meta');
  csp.httpEquiv = 'Content-Security-Policy';
  csp.content = policy;
  doc.head.prepend(csp);
  return '<!doctype html>' + doc.documentElement.outerHTML;
}

export async function openProse(container, response, format, position, signal, onPosition, onError, applyZoom, cfi, prefetchEnabled) {
  const isEpub = format === 'epub';
  let archive,data,plain;
  if (isEpub) {
    data = await response.arrayBuffer();
    try {
      archive = await createArchiveFromJszip(await JSZip.loadAsync(data));
    } catch (error) {
      throw new Error('EPUB 文件损坏，无法读取压缩包。', { cause: error });
    }
  } else {
    plain=await response.blob();
    archive = await createArchiveFromText(plain, { mimeType: 'text/plain' });
  }
  let reader;
  let updates;
  let navigation;
  let manifest;
  let ahead;
  const maxWarmChapter=2*1024*1024;
  const htmlTypes=['text/plain', 'text/html', 'application/xhtml+xml'];
  const resourcePath=item=>item.containerUri ?? decodeURIComponent(item.href.replace(/^file:\/\//, '').split(/[?#]/, 1)[0]);
  const resourceType=(item,params)=>(params.contentType || item.mediaType || '').split(';')[0].trim().toLowerCase();
  function clearAhead() {
    clearTimeout(ahead?.timer);
    ahead=undefined;
  }
  function hidden() { if(document.hidden)clearAhead(); }
  if(isEpub && prefetchEnabled)document.addEventListener('visibilitychange',hidden);
  function prefetch(chapter) {
    const next=manifest.spineItems[chapter+1];
    if(!isEpub || chapter<0 || !next || !prefetchEnabled?.() || signal.aborted || document.hidden) {
      clearAhead();return;
    }
    if(reader.spineItemsManager.get(next.id)?.renderer.getDocumentFrame()?.contentDocument) {clearAhead();return;}
    let path;
    try { path=resourcePath(next); } catch {clearAhead();return;}
    if(ahead?.path===path)return;
    clearAhead();
    const size=archive.recordsByUri.get(path)?.size;
    if(!(size>0 && size<=maxWarmChapter))return;
    const loading={path};
    ahead=loading;
    loading.timer=setTimeout(async () => {
      if(ahead!==loading || signal.aborted || document.hidden || !prefetchEnabled())return;
      try {
        const {body,params}=await generateResourceFromArchive(archive,path);
        if(ahead!==loading || signal.aborted || !htmlTypes.includes(resourceType(next,params)))return;
        const html=await chapterHTML(body,resourceType(next,params));
        if(ahead===loading && html.length<=maxWarmChapter)loading.html=html;
      } catch { /* A failed speculative read is retried only when opened. */ }
    },450);
  }
  const theme = () => document.documentElement.classList.contains('dark') ? 'night' : 'bright';
  const themeObserver = new MutationObserver(() => reader.settings.update({ theme: theme() }));
  function destroy() {
    clearAhead();
    document.removeEventListener('visibilitychange',hidden);
    themeObserver.disconnect();
    updates?.unsubscribe();
    navigation?.unsubscribe();
    reader?.destroy();
    void archive.close().catch(console.error);
  }
  try {
    if (isEpub && !archive.recordsByUri.has('META-INF/container.xml')) {
      throw new Error('EPUB 缺少容器索引，无法预览。');
    }
    if (isEpub && archive.records.some(record => !record.dir && record.size > 64 * 1024 * 1024)) {
      throw new Error('文件包含超过 64 MiB 的单个资源，无法预览。');
    }
    manifest = await generateManifestFromArchive(archive).catch(error => {
      throw new Error(isEpub ? '无法读取 EPUB 目录或元数据。' : '无法读取 TXT 内容。', { cause: error });
    });
    if (!manifest.spineItems.length || (isEpub && manifest.mediaType !== 'application/epub+zip')) {
      throw new Error('文件没有可阅读的内容。');
    }
    signal.throwIfAborted();
    ensureRandomUUID();
    const fallback = isEpub ? { type: 'spineItem', value: Math.max(0, Math.min(position, manifest.spineItems.length - 1)) } : undefined;
    const fixed = manifest.spineItems.every(item => (item.renditionLayout ?? manifest.renditionLayout) === 'pre-paginated');
    container.classList.toggle('fixed-pages', fixed);
    async function mount(target) {
      reader = createReader({
        manifest,
        theme: theme(),
        target,
        getResource: item => defer(async () => {
          const path = resourcePath(item);
          if(ahead?.path===path) {
            const html=ahead.html;
            clearAhead();
            if(html)return new Response(html,{headers:{'Content-Type':'text/html; charset=utf-8'}});
          }
          const { body, params } = await generateResourceFromArchive(archive, path);
          if (body === undefined) throw new Error('书籍资源缺失');
          const kind = resourceType(item,params);
          if (htmlTypes.includes(kind)) {
            return new Response(await chapterHTML(body, kind), { headers: { 'Content-Type': 'text/html; charset=utf-8' } });
          }
          if (manifest.spineItems.some(chapter => chapter.href === item.href) && !/^image\/(png|jpeg|gif|bmp|webp|svg\+xml)$/.test(kind)) {
            throw new Error('章节格式不受支持');
          }
          return new Response(body, { headers: { 'Content-Type': kind || 'application/octet-stream' } });
        }),
      });
      const ready = firstValueFrom(reader.navigation.readingPosition$.pipe(
        filter(value => value.status !== 'pending'), timeout(15000),
      ));
      reader.hookManager.register('item.onBeforeLayout', ({ item }) => {
        const spineItem = reader.spineItemsManager.get(item.id);
        if (spineItem?.renditionLayout === 'reflowable') {
          applyZoom(spineItem.renderer.getDocumentFrame()?.contentDocument);
        }
      });
      reader.mount(container);
      if ((await ready).status === 'error') throw new Error(isEpub ? 'EPUB 章节无法加载。' : 'TXT 内容无法加载。');
    }
    try {
      if (cfi && !/^epubcfi\(\/.+\)$/.test(cfi)) throw new Error('Invalid CFI');
      await mount(cfi ? { type: 'cfi', value: cfi } : fallback);
      if (cfi && (!reader.cfi.getSpineItemFromCfi(cfi) ||
          (!reader.cfi.isRootCfi(cfi) && !reader.cfi.resolveCfi({ cfi }).node))) {
        throw new Error('CFI target unavailable');
      }
    } catch (error) {
      if (!cfi || signal.aborted) throw error;
      reader?.destroy();
      reader = undefined;
      cfi = undefined;
      container.dispatchEvent(new CustomEvent('wb:locatorFallback', { bubbles: true }));
      await mount(fallback);
    }
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
    signal.throwIfAborted();
    if (!cfi && !isEpub && position > 0) {
      // The document can be ready while pagination still reports a single page.
      const { begin } = await firstValueFrom(reader.pagination.state$.pipe(
        filter(state => state.isSettled), timeout(15000),
      ));
      signal.throwIfAborted();
      const last = Math.max(0, begin.numberOfPagesInSpineItem - 1);
      reader.navigation.goToPageOfSpineItem({ spineItemId: 0, pageIndex: Math.min(position, last) });
    }
    updates = reader.pagination.state$.subscribe(({ begin, isSettled }) => {
      if (!isSettled) return;
      const chapter = begin.spineItemIndex ?? 0;
      const page = begin.pageIndexInSpineItem ?? 0;
      const pages = Math.max(1, begin.numberOfPagesInSpineItem);
      const count = manifest.spineItems.length;
      onPosition(isEpub ? chapter : page, isEpub ? count : pages,
        Math.round(100 * (chapter + (page + 1) / pages) / count), begin.cfi,chapter===count-1 && page===pages-1);
      if(prefetchEnabled)prefetch(chapter);
    });
    navigation = reader.navigation.readingPosition$.subscribe(value => {
      if (value.status === 'error') onError();
    });
    const key = href => {
      try {
        const url = new URL(href, 'file:///');
        return url.protocol === 'file:' ? decodeURIComponent(url.pathname) : null;
      } catch { return null; }
    };
    const spine = new Map(manifest.spineItems.map((item, index) => [key(item.containerUri || item.href), index]));
    let entries = 0;
    function outline(items, depth = 0) {
      const result = [];
      for (const { title, href, contents } of items || []) {
        if (++entries > 5000 || depth > 12) break;
        const path = href && key(href);
        const index = path ? spine.get(path) : undefined;
        const fragment = href?.split('#')[1];
        const target = index == null ? undefined : manifest.spineItems[index].href.split('#')[0] + (fragment ? '#' + fragment : '');
        result.push({ title, index, target, children: outline(contents, depth + 1) });
      }
      return result;
    }
    return {
      outline: outline(manifest.nav?.toc),
      prefetch,
      goOutline: target => reader.navigation.goToUrl(target),
      titles: manifest.spineItems.map((item,i)=>item.title || item.id || '第 '+(i+1)+' 章'),
      async sectionText(index) {
        const item=manifest.spineItems[index];
        const path=item.containerUri ?? decodeURIComponent(item.href.replace(/^file:\/\//,'').split(/[?#]/,1)[0]);
        const {body}=await generateResourceFromArchive(archive,path);
        const text=typeof body==='string'?body:await body.text();
        if(!isEpub)return text;
        const doc=new DOMParser().parseFromString(await chapterHTML(text,'text/html'),'text/html');
        doc.querySelectorAll('script,style,noscript').forEach(n=>n.remove());
        return doc.body.textContent;
      },
      locate(index,range){reader.navigation.goToCfi(reader.cfi.generateCfiFromRange(range,manifest.spineItems[index]));},
      frame(index){return reader.spineItemsManager.get(manifest.spineItems[index]?.id)?.renderer.getDocumentFrame()?.contentDocument;},
      relayout: () => reader.layout(),
      turn(forward) {
        const right = forward !== (manifest.readingDirection === 'rtl');
        if (right) reader.navigation.turnRightOrBottom();
        else reader.navigation.turnLeftOrTop();
      },
      go(index) {
        if (isEpub) reader.navigation.goToSpineItem({ indexOrId: index });
        else reader.navigation.goToPageOfSpineItem({ spineItemId: 0, pageIndex: index });
      },
      destroy,
    };
  } catch (error) {
    destroy();
    if (cfi && !signal.aborted) {
      container.dispatchEvent(new CustomEvent('wb:locatorFallback',{bubbles:true}));
      return openProse(container,new Response(isEpub?data:plain),format,position,signal,onPosition,onError,applyZoom,undefined,prefetchEnabled);
    }
    throw error;
  }
}
