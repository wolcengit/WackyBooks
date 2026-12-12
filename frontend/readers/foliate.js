import './node_modules/foliate-js/view.js';

export async function openFoliate(host, response, start = 0, onRelocate, onError, signal, format) {
  const blob = await response.blob();
  signal.throwIfAborted();
  const file = new File([blob], `book.${format}`, { type: blob.type });
  const view = document.createElement('foliate-view');
  view.style.cssText = 'display:block;width:100%;height:100%;';
  host.replaceChildren(view);
  view.addEventListener('relocate', event => {
    const detail = event.detail || {};
    onRelocate?.(detail.index || 0, view.book?.sections?.length || 1, detail.fraction || 0);
  });
  view.addEventListener('error', () => onError?.());
  try {
    await view.open(file);
    signal.throwIfAborted();
  } catch (error) {
    view.remove();
    throw error;
  }
  view.renderer?.setAttribute('flow', 'paginated');
  if (start) view.goTo?.({ index: start });
  return { turn: forward => (forward ? view.goRight() : view.goLeft()), go: index => view.goTo?.({ index }), destroy: () => view.remove() };
}
