import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue';
import { useStorage } from '@vueuse/core';
import { zoomText } from '../lib/readerZoom.js';
import { bookURL } from '../format.js';

export function useReader({ api, catalog, signed, identity, notice }, { page, book }, audio) {
  const position = ref(0), progress = ref(null), pageCount = ref(null), textReader = ref(null);
  const proseReader = ref(null), foliateReader = ref(null), imageHost = ref(null), imageSource = ref(null), videoSource = ref(null);
  let readerView;
  let csvPageSize = 50;
  const csvRows = ref(null);
  const configPreview = ref(null);
  const markdownPreview = ref(null);
  const chmTitles = ref([]), chmBody = ref(''), chmReader = ref(null);
  const imageReady = ref(false);
  const csvPageCount = computed(() => csvRows.value ? Math.max(1, Math.ceil((csvRows.value.length - 1) / csvPageSize)) : 0);
  const csvPageRows = computed(() => csvRows.value?.slice(position.value * csvPageSize + 1, (position.value + 1) * csvPageSize + 1));
  const imageFormats = ['png', 'jpg', 'jpeg', 'gif', 'bmp', 'webp'];
  const foliateFormats = ['mobi', 'azw', 'azw3', 'fb2', 'cbz'];
  const paginatedBook = computed(() => foliateFormats.includes(book.value?.Format) || ['epub', 'txt'].includes(book.value?.Format));
  const canZoom = computed(() => paginatedBook.value || ['md', 'chm'].includes(book.value?.Format));
  const zoom = useStorage('wackybooks-reader-zoom', 100);
  const applyZoom = doc => zoomText(doc, zoom.value);
  watch(zoom, () => readerView?.relayout?.());
  const videoFormats = ['mp4', 'webm'];
  const compatibleVideo = ref(false), videoWarning = ref('');

  const previewBusy = ref(false), previewError = ref('');
  let previewController;
  let scrollTimer, readerGeneration = 0, activeReading = null;

  function loadReaderModule(path) {
    return import(/* @vite-ignore */ path);
  }

  function readingActive() {
    return document.visibilityState === 'visible' && document.hasFocus();
  }
  function savePosition(reading, keepalive = false) {
    if (reading !== activeReading || !signed.value) return;
    const now = performance.now();
    const elapsedMS = reading.since === null ? 0 : Math.min(30000, Math.round(now - reading.since));
    reading.since = readingActive() ? now : null;
    const savedPosition = csvRows.value ? position.value * csvPageSize : position.value;
    const payload = { id: reading.id, position: savedPosition, progress: progress.value, elapsedMS };
    // Keep writes for the current reading visit in the order that changes occurred.
    reading.pending = reading.pending.then(async () => {
      if (!signed.value || identity.value !== reading.identity) return;
      const record = await (await api('/api/reading', 'POST', payload, keepalive)).json();
      catalog.value.reading[reading.id] = record;
    }).catch(error => { if (activeReading === reading) notice.value = error.message; });
  }
  function setPage(value) {
    if (Number.isInteger(value) && value >= 0 && value < pageCount.value) readerView?.go(value);
  }
  function turnProse(forward) { readerView?.turn(forward); }
  function followCHMLink(event) {
    const link = event.target.closest('a[data-chapter]');
    if (!link) return;
    event.preventDefault();
    readerView?.go(Number(link.dataset.chapter), link.dataset.fragment);
  }
  function changeCsvPage(value) {
    if (!activeReading || value < 0 || value >= csvPageCount.value) return;
    position.value = value;
    progress.value = Math.round(100 * (value + 1) / csvPageCount.value);
    savePosition(activeReading);
  }
  function toggleImageFullscreen() {
    if (document.fullscreenElement === imageHost.value) void document.exitFullscreen();
    else void imageHost.value?.requestFullscreen().catch(error => { notice.value = error.message; });
  }
  function textProgress() {
    const element = textReader.value;
    if (!element) return null;
    const range = element.scrollHeight - element.clientHeight;
    return range <= 0 ? 100 : Math.min(100, Math.max(0, Math.round(100 * element.scrollTop / range)));
  }
  function textScroll() {
    if (!activeReading || !textReader.value || configPreview.value?.chunked) return;
    position.value = Math.max(0, Math.round(textReader.value.scrollTop));
    progress.value = textProgress();
    clearTimeout(scrollTimer);
    const reading = activeReading;
    scrollTimer = setTimeout(() => savePosition(reading), 250);
  }
  function trackVisibility() {
    if (!activeReading) return;
    if (readingActive()) {
      if (activeReading.since === null) activeReading.since = performance.now();
    } else if (activeReading.since !== null) savePosition(activeReading, true);
  }
  function flushReading() {
    if (activeReading) {
      savePosition(activeReading, true);
      activeReading.since = null;
    }
  }
  const txtEncoding = ref(''), detectedEncoding = ref('');
  const readingID = computed(() => signed.value && page.value === 'read' ? book.value?.ID : null);
  watch(readingID, () => { txtEncoding.value = ''; compatibleVideo.value = false; });
  watch([readingID, txtEncoding, compatibleVideo], async ([id, encoding, compatible]) => {
    videoWarning.value = '';
    const originalDuration = compatible ? videoSource.value?.querySelector('video')?.duration : undefined;
    detectedEncoding.value = '';
    clearTimeout(scrollTimer);
    flushReading();
    const lastSave = activeReading?.pending;
    if (activeReading) clearInterval(activeReading.timer);
    activeReading = null;
    const generation = ++readerGeneration;
    readerView?.destroy();
    readerView = undefined;
    previewController?.abort();
    const controller = new AbortController();
    previewController = controller;
    csvRows.value = null;
    configPreview.value = null;
    markdownPreview.value = null;
    chmTitles.value = [];
    chmBody.value = '';
    imageReady.value = false;
    previewBusy.value = false;
    previewError.value = '';
    pageCount.value = null;
    progress.value = null;
    const item = id && book.value;
    if (!item) return;
    await lastSave;
    if (generation !== readerGeneration) return;
    const previous = catalog.value.reading[id];
    position.value = previous?.Position || 0;
    try {
      if (item.Format === 'pdf') {
        progress.value = previous?.Progress ?? null;
      } else if (item.Format === 'chm') {
        previewBusy.value = true;
        const get = async action => (await api(bookURL(item, action), 'GET', undefined, false, controller.signal)).json();
        const titles = await get('manifest');
        if (generation !== readerGeneration) return;
        chmTitles.value = titles;
        pageCount.value = titles.length;
        position.value = Math.max(0, Math.min(position.value, titles.length - 1));
        const go = async (index, fragment) => {
          if (index < 0 || index >= titles.length || controller.signal.aborted) return;
          previewBusy.value = true;
          previewError.value = '';
          try {
            if (index !== position.value || !chmBody.value) {
              const body = await get('chapter?index=' + index);
              if (controller.signal.aborted) return;
              chmBody.value = body;
              position.value = index;
              progress.value = Math.round(100 * (index + 1) / titles.length);
              if (activeReading) savePosition(activeReading);
            }
          } catch (error) {
            if (!controller.signal.aborted) previewError.value = error.message;
            return;
          } finally {
            if (!controller.signal.aborted) previewBusy.value = false;
          }
          await nextTick();
          const host = chmReader.value;
          if (controller.signal.aborted || !host) return;
          host.scrollTop = 0;
          if (fragment) {
            host.querySelector('[data-anchor="' + CSS.escape(fragment) + '"]')?.scrollIntoView({ block: 'start' });
          }
        };
        readerView = { go, turn: forward => go(position.value + (forward ? 1 : -1)), destroy() {} };
        await go(position.value);
        if (generation !== readerGeneration) return;
      } else {
        previewBusy.value = true;
        const fileURL = bookURL(item, 'file') + '?preview=1';
        const fetchPage = index => api(fileURL + '&page=' + index + '&encoding=' + (encoding || detectedEncoding.value), 'GET', undefined, false, controller.signal);
        const response = videoFormats.includes(item.Format) || imageFormats.includes(item.Format) ? null : await fetchPage(position.value);
        if (generation !== readerGeneration) return;
        detectedEncoding.value = response?.headers.get('X-Text-Encoding') || '';
        if (response?.headers.has('X-Text-Pages')) {
          const show = async part => {
            const text = await part.text();
            if (generation !== readerGeneration) return;
            position.value = Number(part.headers.get('X-Text-Page'));
            pageCount.value = Number(part.headers.get('X-Text-Pages'));
            progress.value = Math.round(100 * (position.value + 1) / pageCount.value);
            configPreview.value = { text, chunked: true };
            if (textReader.value) textReader.value.scrollTop = 0;
            if (activeReading) savePosition(activeReading);
          };
          await show(response);
          if (generation !== readerGeneration) return;
          const go = async index => {
            if (previewBusy.value || index < 0 || index >= pageCount.value) return;
            previewBusy.value = true;
            try { await show(await fetchPage(index)); }
            catch (error) { if (generation === readerGeneration) notice.value = error.message; }
            finally { if (generation === readerGeneration) previewBusy.value = false; }
          };
          readerView = { go, turn: forward => go(position.value + (forward ? 1 : -1)), destroy() {} };
        } else if (item.Format === 'md') {
          const text = await response.text();
          if (generation !== readerGeneration) return;
          try {
            const { renderMarkdown } = await loadReaderModule('/vendor/readers/markdown.js');
            if (generation !== readerGeneration) return;
            markdownPreview.value = renderMarkdown(text);
          } catch {
            if (generation !== readerGeneration) return;
            markdownPreview.value = `<pre>${text.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;')}</pre>`;
          }
          await nextTick();
        } else if (foliateFormats.includes(item.Format)) {
          const { openFoliate } = await loadReaderModule('/vendor/readers/foliate.js');
          await nextTick();
          if (generation !== readerGeneration) return;
          const view = await openFoliate(foliateReader.value, response, position.value,
            (index, count, fraction) => {
              if (generation !== readerGeneration) return;
              const percent = Math.round(100 * (Number.isFinite(fraction) ? fraction : (index + 1) / count));
              const changed = index !== position.value || percent !== progress.value;
              position.value = index;
              pageCount.value = count;
              progress.value = percent;
              if (changed && activeReading) savePosition(activeReading);
            }, () => {
              if (generation !== readerGeneration) return;
              previewError.value = '章节加载失败，请重新打开书籍。';
              pageCount.value = null;
              readerView?.destroy();
              readerView = undefined;
            }, controller.signal, item.Format, applyZoom);
          if (generation !== readerGeneration) { view.destroy(); return; }
          readerView = view;
        } else if (['epub', 'txt'].includes(item.Format)) {
          const { openProse } = await loadReaderModule('/prose-reader.js');
          if (generation !== readerGeneration) return;
          await nextTick();
          if (generation !== readerGeneration) return;
          const stopWithError = () => {
            if (generation !== readerGeneration) return;
            previewError.value = item.Format === 'epub' ? 'EPUB 章节无法加载，预览已停止。' : 'TXT 预览失败。';
            pageCount.value = null;
            readerView?.destroy();
            readerView = undefined;
          };
          const view = await openProse(proseReader.value, response, item.Format, position.value, controller.signal,
            (index, count, percent) => {
              if (generation !== readerGeneration) return;
              const changed = index !== position.value || percent !== progress.value;
              position.value = index;
              pageCount.value = count;
              progress.value = percent;
              if (changed && activeReading) savePosition(activeReading);
            }, stopWithError, applyZoom);
          if (generation !== readerGeneration) {
            view.destroy();
            return;
          }
          readerView = view;
        } else if (videoFormats.includes(item.Format)) {
          const { openVideo } = await loadReaderModule('/vendor/readers/video.js');
          await nextTick();
          if (generation !== readerGeneration) return;
          progress.value = previous?.Progress ?? null;
          const resume = progress.value === 100 ? 0 : position.value;
          const source = compatible ? fileURL + '&compat=1&start=' + resume : fileURL;
          readerView = openVideo(videoSource.value, source, code => {
            if (generation !== readerGeneration) return;
            previewError.value = compatible ? '兼容播放失败，请检查服务器 FFmpeg 是否可用或正在忙碌。'
              : code === 2 ? '视频传输中断，请检查网络和代理的分段请求设置。'
              : item.Format === 'mp4' ? '无法解码此 MP4，请尝试兼容播放。' : '视频无法播放，可能是编码不支持或文件已损坏。';
          }, {
            format: item.Format,
            resume, compatible, originalDuration,
            onNoVideo() {
              if (generation === readerGeneration && item.Format === 'mp4' && !compatible) {
                videoWarning.value = '未检测到画面，请尝试兼容播放。';
              }
            },
            onPlay: () => audio.element.value?.pause(),
            onPosition(seconds, percent, flush) {
              if (generation !== readerGeneration) return;
              position.value = seconds;
              progress.value = percent;
              if (flush && activeReading) savePosition(activeReading);
            },
          });
        } else if (imageFormats.includes(item.Format)) {
          const { default: Viewer } = await loadReaderModule('/vendor/readers/viewer.js');
          await nextTick();
          if (generation !== readerGeneration) return;
          const image = imageSource.value;
          await image.decode();
          if (generation !== readerGeneration) return;
          readerView = new Viewer(image, {
            inline: true, navbar: false, title: false, button: false, transition: false,
            toolbar: { zoomIn: 1, zoomOut: 1, oneToOne: 1, reset: 1, rotateLeft: 1,
              rotateRight: 1, flipHorizontal: 1, flipVertical: 1 },
          });
          imageReady.value = true;
          position.value = 0;
          progress.value = 100;
        } else {
          const text = await response.text();
          if (generation !== readerGeneration) return;
          if (item.Format === 'csv') {
            const { default: Papa } = await loadReaderModule('/vendor/readers/csv.js');
            if (generation !== readerGeneration) return;
            const { data, errors } = Papa.parse(text, { delimiter: ',', skipEmptyLines: 'greedy' });
            if (errors.length || !data.length || data.some(row => row.length !== data[0].length)) {
              throw new Error('不是合法 CSV。');
            }
            csvPageSize = catalog.value.pageSizes?.CSV ?? 50;
            csvRows.value = data;
            position.value = Math.max(0, Math.min(Math.floor(position.value / csvPageSize), csvPageCount.value - 1));
            progress.value = Math.round(100 * (position.value + 1) / csvPageCount.value);
          } else {
            let html = '';
            try {
              const { highlight } = await loadReaderModule('/vendor/readers/config.js');
              html = await highlight(text, item.Format);
            } catch {
              // Keep malformed configuration files readable as plain text.
            }
            if (generation !== readerGeneration) return;
            configPreview.value = { text, html };
            await nextTick();
            if (generation !== readerGeneration) return;
            textReader.value.scrollTop = position.value;
            position.value = Math.round(textReader.value.scrollTop);
            progress.value = textProgress();
          }
        }
        if (generation !== readerGeneration) return;
        previewBusy.value = false;
      }
      const reading = { id, identity: identity.value, since: readingActive() ? performance.now() : null, pending: Promise.resolve() };
      activeReading = reading;
      savePosition(reading);
      reading.timer = setInterval(() => {
        if (readingActive()) savePosition(reading);
      }, 15000);
    } catch (error) {
      if (generation !== readerGeneration) return;
      previewBusy.value = false;
      if (imageFormats.includes(item.Format)) previewError.value = '图片过大或无法解码，请下载原文件查看。';
      else if (videoFormats.includes(item.Format)) previewError.value = '视频播放器加载失败。';
      else previewError.value = error.message || '预览失败。';
    }
  });

  const listeners = [
    [window, 'focus', trackVisibility],
    [window, 'blur', trackVisibility],
    [window, 'pageshow', trackVisibility],
    [window, 'pagehide', flushReading],
    [document, 'visibilitychange', trackVisibility],
  ];
  onMounted(() => {
    for (const [target, event, handler] of listeners) target.addEventListener(event, handler);
  });
  onUnmounted(() => {
    for (const [target, event, handler] of listeners) target.removeEventListener(event, handler);
    ++readerGeneration;
    previewController?.abort();
    readerView?.destroy();
    clearTimeout(scrollTimer);
    if (activeReading) clearInterval(activeReading.timer);
  });

  return { zoom, canZoom, paginatedBook, compatibleVideo, videoWarning, chmTitles, chmBody, chmReader, followCHMLink, txtEncoding, detectedEncoding, position, progress, pageCount, textReader, proseReader, imageHost, imageSource, videoSource, foliateReader, csvRows, csvPageCount, csvPageRows, configPreview, markdownPreview, imageReady, imageFormats, previewBusy, previewError, setPage, turnProse, changeCsvPage, toggleImageFullscreen, textScroll };
}
