// Keep at most one adjacent response in the reader's memory. Foreground requests
// still use their normal API error handling if the speculative request fails.
export function sectionPrefetch(signal, url, limit = 2 * 1024 * 1024) {
  let entry;
  function clear() {
    if (!entry) return;
    clearTimeout(entry.timer);
    entry.controller.abort();
    entry = null;
  }
  function eligible() {
    return !signal.aborted && !document.hidden && navigator.onLine &&
      !navigator.connection?.saveData && !['2g', 'slow-2g'].includes(navigator.connection?.effectiveType);
  }
  function visibility() { if (document.hidden) clear(); }
  document.addEventListener('visibilitychange', visibility);
  signal.addEventListener('abort', () => {
    clear();
    document.removeEventListener('visibilitychange', visibility);
  }, { once:true });
  async function fetchSmall(path, controller) {
    const timer = setTimeout(() => controller.abort(), 8000);
    let reader;
    try {
      const response = await fetch(path, { signal:controller.signal, priority:'low', cache:'no-store' });
      reader = response.body?.getReader();
      if (!response.ok || !reader || Number(response.headers.get('Content-Length')) > limit) return null;
      const chunks = [];
      let size = 0;
      while (true) {
        const { value, done } = await reader.read();
        if (done) break;
        size += value.length;
        if (size > limit) return null;
        chunks.push(value);
      }
      return new Response(new Blob(chunks), { headers:response.headers });
    } catch { return null; }
    finally {
      clearTimeout(timer);
      if (reader) void reader.cancel().catch(() => {});
    }
  }
  return {
    next(index, count, enabled) {
      if (!enabled || index < 0 || index + 1 >= count || !eligible()) { clear();return; }
      const path=url(index+1);
      if (entry?.path===path) return;
      clear();
      const pending={path,controller:new AbortController()};
      pending.timer=setTimeout(() => {
        if (entry!==pending || !eligible()) { if(entry===pending)clear();return; }
        void fetchSmall(path,pending.controller).then(response => {pending.response=response;});
      }, 450);
      entry=pending;
    },
    take(index) {
      const response=!signal.aborted && !document.hidden && entry?.path===url(index) ? entry.response : null;
      clear();
      return response;
    },
  };
}
