import './node_modules/foliate-js/view.js';

export async function openFoliate(host, source, start = 0, onRelocate, onError) {
  const response = await fetch(source);
  if (!response.ok) throw new Error('文件资源不存在。');
  const blob = await response.blob();
  const file = new File([blob], source.split('/').pop() || 'book');
  const view = document.createElement('foliate-view');
  view.style.cssText = 'display:block;width:100%;height:100%;';
  host.replaceChildren(view);
  view.addEventListener('relocate', event => {
    const detail = event.detail || {};
    onRelocate?.(detail.index || 0, view.book?.sections?.length || 1, detail.fraction || 0);
  });
  view.addEventListener('error', () => onError?.());
  await view.open(file);
  view.renderer?.setAttribute('flow', 'paginated');
  if (start) view.goTo?.({ index: start });
  return { turn: forward => (forward ? view.goRight() : view.goLeft()), go: index => view.goTo?.({ index }), destroy: () => view.remove() };
}
