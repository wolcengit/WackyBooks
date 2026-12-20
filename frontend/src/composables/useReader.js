import { restoreTextPosition, scrollLocator, sectionProgress, visibleTextPosition } from '../lib/readingTools.js';
import { videoFormats, imageFormats, downloadFormats } from '../lib/media.js';
import { playbackMode, preferredSubtitle } from '../lib/video.js';
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue';
import { useStorage } from '@vueuse/core';
import { zoomText } from '../lib/readerZoom.js';
import { bookURL } from '../format.js';
import { sectionPrefetch } from '../lib/sectionPrefetch.js';

export function useReader({ api, catalog, signed, identity, notice, sync, onLogout }, { page, book }, audio) {
  const position = ref(0), progress = ref(null), pageCount = ref(null), textReader = ref(null);
  const reachedEnd=ref(false);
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
  const foliateFormats = ['mobi', 'azw', 'azw3', 'fb2', 'cbz'];
  const paginatedBook = computed(() => foliateFormats.includes(book.value?.Format) || ['epub', 'txt'].includes(book.value?.Format));
  const canZoom = computed(() => paginatedBook.value || ['md', 'chm'].includes(book.value?.Format));
  const zoom = useStorage('wackybooks-reader-zoom', 100);
  const prefetchNext = useStorage('wackybooks-prefetch-next-chapter', false);
  watch(prefetchNext, enabled => readerView?.prefetch?.(enabled ? position.value : -1));
  const applyZoom = doc => zoomText(doc, zoom.value);
  watch(zoom, async () => {
    if (readerView?.relayout) return readerView.relayout();
    const host = chmReader.value || textReader.value;
    if (!host || !activeReading) return;
    const root = chmReader.value === host ? host.firstElementChild || host : host;
    const reading = activeReading;
    const Text = visibleTextPosition(host, root);
    await nextTick();
    if (Text && activeReading === reading) restoreTextPosition(host, root, { ...locator, Text });
  }, { flush: 'sync' });
  const emptyVideo = () => ({ audio: [], subtitles: [], audioID: '', subtitleID: '', duration: 0, mode: '', delay: 0, delayDraft: 0, streaming: false, hdr: '', tone: false, bitmap: false });
  const videoState = ref(emptyVideo()), videoReload = ref(0);
  let nativeVideoActive = false;
  function handoffVideo() {
    readerView?.checkpoint?.();
    nativeVideoActive = true;
    videoSource.value?.querySelector('video')?.pause();
  }
  function nativePosition(state) {
    if (!activeReading || activeReading.id !== state.id) return;
    if (Number.isFinite(state.position)) {
      position.value = Math.floor(state.position);
      progress.value = state.progress;
      savePosition(activeReading);
    }
    if (state.closed) {
      nativeVideoActive = false;
      readerView?.restart?.(false);
    }
  }
  function retryVideo() { videoReload.value++; }
  watch(audio.playing, playing => {
    if (playing) videoSource.value?.querySelector('video')?.pause();
  });
  function restartVideo() { readerView?.restart?.(); }
  function seekVideo(seconds) { readerView?.seek?.(seconds); }
  function selectAudio(id) {
    videoState.value.audioID = id;
    readerView?.restart?.();
  }
  function selectSubtitle(id) {
    videoState.value.subtitleID = id;
    readerView?.selectSubtitle?.();
  }
  function delaySubtitle() {
    const state = videoState.value;
    state.delayDraft = Math.min(60, Math.max(-60, Number(state.delayDraft) || 0));
    if (state.delayDraft === state.delay) return;
    state.delay = state.delayDraft;
    readerView?.setDelay?.();
  }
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
  const pdfStart = ref(null);
  let locator, visit;
  function pdfPage(index, count) {
    if (!activeReading || !count || index < 0) return;
    position.value = index;
    progress.value = Math.round(100 * (index + 1) / count);
    locator = { V: 1 };
    savePosition(activeReading);
  }
  let jumpTarget;
  function jumpFromLibrary(mark) { jumpTarget=mark; }
  function mark() {
    if (!visit || !activeReading) return null;
    return { ...snapshot(), ID: visit.id, ContentVersion: visit.record.ContentVersion };
  }
  function jump(mark) {
    if (!visit || visit.id !== mark.ID || visit.record.ContentVersion !== mark.ContentVersion) return;
    jumpTarget = mark;
    videoReload.value++;
  }
  function snapshot() {
    return { Position: csvRows.value ? position.value * csvPageSize : position.value,
      Progress: progress.value, Locator: locator };
  }
  function savePosition(reading, keepalive = false) {
    if (reading !== activeReading || !signed.value) return;
    const now = performance.now();
    const elapsedMS = reading.since === null ? 0 : Math.min(30000, Math.round(now - reading.since));
    reading.since = readingActive() ? now : null;
    if (reading.visit) {
      const data = snapshot();
      const signature = JSON.stringify(data);
      const Heartbeat = signature === reading.last;
      reading.last = signature;
      reading.pending = sync.save(reading.visit, { ...data, ElapsedMS: elapsedMS, Heartbeat });
      return reading.pending;
    }
    const savedPosition = csvRows.value ? position.value * csvPageSize : position.value;
    const payload = { id: reading.id, position: savedPosition, progress: progress.value, elapsedMS };
    // Keep writes for the current reading visit in the order that changes occurred.
    reading.pending = reading.pending.then(async () => {
      if (!signed.value || identity.value !== reading.identity) return;
      const record = await (await api('/api/reading', 'POST', payload, keepalive)).json();
      catalog.value.reading[reading.id] = record;
    }).catch(error => { if (activeReading === reading) notice.value = error.message; });
  }
  function markNavigation() {
    if (activeReading) activeReading.navigated = true;
  }
  function setPage(value) {
    markNavigation();
    if (Number.isInteger(value) && value >= 0 && value < pageCount.value) readerView?.go(value);
  }
  function turnProse(forward) { markNavigation(); readerView?.turn(forward); }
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
  function restoreScroll(fallback) {
    const el = textReader.value;
    if (el && !restoreTextPosition(el, el, locator, fallback) && locator?.Text) {
      notice.value = '原正文位置已失效，已按滚动比例恢复';
    }
  }
  function textProgress() {
    const element = textReader.value;
    if (!element) return null;
    const range = element.scrollHeight - element.clientHeight;
    return range <= 0 ? 100 : Math.min(100, Math.max(0, Math.round(100 * element.scrollTop / range)));
  }
  function chmScroll(){
    const el=chmReader.value, reading=activeReading;
    if(!el||!reading?.navigated||previewBusy.value)return;
    const {Ratio,percent}=sectionProgress(el,position.value,pageCount.value);
    locator=scrollLocator(el,el.firstElementChild || el,Ratio);
    progress.value=percent;
    clearTimeout(scrollTimer);scrollTimer=setTimeout(()=>savePosition(reading),250);
  }
  function textScroll() {
    if (!activeReading?.navigated || !textReader.value || previewBusy.value) return;
    const el = textReader.value;
    const {Ratio} = sectionProgress(el,0,1);
    locator = scrollLocator(el,el,Ratio,detectedEncoding.value);
    if (configPreview.value?.chunked) {
      const {Ratio,percent}=sectionProgress(el,position.value,pageCount.value);
      locator.Ratio=Ratio;
      progress.value=percent;
      clearTimeout(scrollTimer);
      const reading = activeReading;
      scrollTimer = setTimeout(() => savePosition(reading), 250);
      return;
    }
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
    } else flushReading();
  }
  function flushReading() {
    if (activeReading) {
      readerView?.checkpoint?.();
      savePosition(activeReading, true);
      activeReading.since = null;
    }
  }
  const txtEncoding = ref(''), detectedEncoding = ref('');
  const readingID = computed(() => signed.value && page.value === 'read' ? book.value?.ID : null);
  let retryPlayback;
  watch(readingID, () => { txtEncoding.value = ''; compatibleVideo.value = false; retryPlayback = undefined; });
  watch(compatibleVideo, async () => {
    if (!readerView?.restart) return;
    previewError.value = '';
    const retry = retryPlayback;
    retryPlayback = undefined;
    const view = readerView;
    await nextTick();
    if (view === readerView) view?.restart?.(retry);
  });
  watch([readingID, txtEncoding, videoReload], async ([id, encoding]) => {
    videoWarning.value = '';
    videoState.value = emptyVideo();
    detectedEncoding.value = '';
    clearTimeout(scrollTimer);
    flushReading();
    const lastSave = activeReading?.pending;
    if (activeReading) clearInterval(activeReading.timer);
    sync.close(visit);
    visit = locator = null;
    pdfStart.value = null;
    nativeVideoActive = false;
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
    reachedEnd.value=false;
    const item = id && book.value;
    if (!item) return;
    await lastSave;
    if (generation !== readerGeneration) return;
    try {
      const opened = await sync.open('book', item, () => videoReload.value++);
      if (generation !== readerGeneration) { sync.close(opened); return; }
      visit = opened;
      if (visit) visit.snapshot = snapshot;
      const target = jumpTarget;
      jumpTarget = null;
      const jumping = target && target.ID === id && target.ContentVersion === visit?.record.ContentVersion;
      if(target && target.ID===id && !jumping)notice.value='文件版本已变化，已恢复当前版本进度';
      const previous = jumping ? target : visit?.record || catalog.value.reading[id];
      position.value = previous?.Position || 0;
      locator = previous?.Locator ?? null;
      let initialCFI = locator?.CFI;
      if (downloadFormats.includes(item.Format)) {
        previewError.value = '此格式暂不支持在线预览，请下载原文件查看。';
        return;
      }
      if (item.Format === 'pdf') {
        pdfStart.value = { id, generation, page: locator || position.value ? position.value : undefined };
        progress.value = previous?.Progress ?? null;
      } else if (item.Format === 'chm') {
        previewBusy.value = true;
        const get = async action => (await api(bookURL(item, action), 'GET', undefined, false, controller.signal)).json();
        const titles = await get('manifest');
        if (generation !== readerGeneration) return;
        chmTitles.value = titles;
        pageCount.value = titles.length;
        const ahead=sectionPrefetch(controller.signal,index=>bookURL(item,'chapter?index='+index));
        const prefetch=index=>ahead.next(index,titles.length,prefetchNext.value);
        position.value = Math.max(0, Math.min(position.value, titles.length - 1));
        const go = async (index, fragment, resume) => {
          if (index < 0 || index >= titles.length || controller.signal.aborted) return;
          previewBusy.value = true;
          previewError.value = '';
          try {
            if (index !== position.value || !chmBody.value) {
              const cached = ahead.take(index);
              const prepared = cached && await cached.json().catch(() => null);
              const body = typeof prepared === 'string' ? prepared : await get('chapter?index=' + index);
              if (controller.signal.aborted) return;
              chmBody.value = body;
              position.value = index;
              progress.value = Math.round(100 * (index + 1) / titles.length);
            }
            locator = resume ?? (fragment ? { V: 1, Anchor: fragment.slice(0, 256) } : null);
          } catch (error) {
            if (!controller.signal.aborted) previewError.value = error.message;
            return;
          } finally {
            if (!controller.signal.aborted) previewBusy.value = false;
          }
          await nextTick();
          const host = chmReader.value;
          if (controller.signal.aborted || !host) return;
          const root = host.firstElementChild || host;
          if (!restoreTextPosition(host, root, locator) && (locator?.Text || locator?.Anchor)) {
            notice.value = '原正文位置已失效，已按章节和滚动比例恢复';
          }
          const {Ratio,percent}=sectionProgress(host,index,titles.length);
          progress.value=percent;
          if (activeReading) {
            locator={...scrollLocator(host,root,Ratio),Anchor:locator?.Anchor};
            savePosition(activeReading);
          }
          prefetch(index);
        };
        readerView = { go, prefetch, turn: forward => go(position.value + (forward ? 1 : -1)), destroy() {} };
        await go(position.value, undefined, locator);
        if (generation !== readerGeneration) return;
      } else {
        previewBusy.value = true;
        const fileURL = bookURL(item, 'file') + '?preview=1';
        const pagePath = index => fileURL + '&page=' + index + '&encoding=' + encodeURIComponent(encoding || detectedEncoding.value);
        const fetchPage = index => api(pagePath(index), 'GET', undefined, false, controller.signal);
        const response = videoFormats.includes(item.Format) || imageFormats.includes(item.Format) ? null : await fetchPage(position.value);
        if (generation !== readerGeneration) return;
        detectedEncoding.value = response?.headers.get('X-Text-Encoding') || '';
        if (locator?.Encoding && locator.Encoding !== detectedEncoding.value) {
          if (initialCFI) notice.value = '文本编码已变化，已按页码恢复';
          initialCFI = undefined;
          if (!locator.Text && locator.Ratio == null) locator = null;
        }
        if (response?.headers.has('X-Text-Pages')) {
          const ahead=sectionPrefetch(controller.signal,pagePath);
          const prefetch=index=>ahead.next(index,pageCount.value,prefetchNext.value);
          const show = async (part, resume) => {
            const text = await part.text();
            if (generation !== readerGeneration) return;
            position.value = Number(part.headers.get('X-Text-Page'));
            pageCount.value = Number(part.headers.get('X-Text-Pages'));
            progress.value = Math.round(100 * (position.value + 1) / pageCount.value);
            configPreview.value = { text, chunked: true };
            await nextTick();
            if (generation !== readerGeneration) return;
            locator = resume ?? null;
            restoreScroll(0);
            const el = textReader.value;
            if (el) {
              const {Ratio,percent}=sectionProgress(el,position.value,pageCount.value);
              if (activeReading) locator=scrollLocator(el,el,Ratio,detectedEncoding.value);
              progress.value=percent;
            }
            if (activeReading) savePosition(activeReading);
            prefetch(position.value);
          };
          await show(response, locator);
          if (generation !== readerGeneration) return;
          const go = async index => {
            if (previewBusy.value || index < 0 || index >= pageCount.value) return;
            previewBusy.value = true;
            try {
              const cached=ahead.take(index);
              await show(cached?.headers.get('X-Text-Page')===String(index) ? cached : await fetchPage(index));
            }
            catch (error) { if (generation === readerGeneration) notice.value = error.message; }
            finally { if (generation === readerGeneration) previewBusy.value = false; }
          };
          readerView = { go, prefetch, turn: forward => go(position.value + (forward ? 1 : -1)), destroy() {} };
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
          restoreScroll(position.value);
        } else if (foliateFormats.includes(item.Format)) {
          const { openFoliate } = await loadReaderModule('/vendor/readers/foliate.js');
          await nextTick();
          if (generation !== readerGeneration) return;
          const view = await openFoliate(foliateReader.value, response, position.value,
            (index, count, fraction, cfi) => {
              if (generation !== readerGeneration) return;
              reachedEnd.value=index===count-1 && fraction>=1;
              const percent = Math.round(100 * (Number.isFinite(fraction) ? fraction : (index + 1) / count));
              const changed = index !== position.value || percent !== progress.value || cfi !== locator?.CFI;
              locator = cfi ? { V: 1, CFI: cfi, Encoding: detectedEncoding.value } : null;
              position.value = index;
              pageCount.value = count;
              progress.value = percent;
              if (changed && activeReading) {
                if (activeReading.navigated || !activeReading.visit) savePosition(activeReading);
                else activeReading.last = JSON.stringify(snapshot());
              }
            }, () => {
              if (generation !== readerGeneration) return;
              previewError.value = '章节加载失败，请重新打开书籍。';
              pageCount.value = null;
              readerView?.destroy();
              readerView = undefined;
            }, controller.signal, item.Format, applyZoom, initialCFI);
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
            (index, count, percent, cfi, complete) => {
              if (generation !== readerGeneration) return;
              reachedEnd.value=complete===true;
              const changed = index !== position.value || percent !== progress.value || cfi !== locator?.CFI;
              locator = cfi ? { V: 1, CFI: cfi, Encoding: detectedEncoding.value } : null;
              position.value = index;
              pageCount.value = count;
              progress.value = percent;
              if (changed && activeReading) {
                if (activeReading.navigated || !activeReading.visit) savePosition(activeReading);
                else activeReading.last = JSON.stringify(snapshot());
              }
            }, stopWithError, applyZoom, initialCFI, () => prefetchNext.value);
          if (generation !== readerGeneration) {
            view.destroy();
            return;
          }
          readerView = view;
        } else if (videoFormats.includes(item.Format)) {
          const [{ openVideo }, info] = await Promise.all([
            loadReaderModule('/vendor/readers/video.js'),
            api(bookURL(item, 'video'), 'GET', undefined, false, controller.signal).then(r => r.json()),
          ]);
          await nextTick();
          if (generation !== readerGeneration) return;
          progress.value = previous?.Progress ?? null;
          const state = videoState.value;
          state.probeFailed = !info.Video;
          state.duration = info.Duration || 0;
          state.hdr = info.HDR || '';
          state.tone = !!state.hdr && !window.matchMedia('(dynamic-range: high)').matches;
          state.audio = info.Audio || [];
          state.audioID = (state.audio.find(a => a.Default) || state.audio[0])?.ID ?? '';
          state.subtitles = info.Subtitles || [];
          const key = ['wackybooks-subtitles', identity.value?.source, identity.value?.username, id].join(':');
          let saved;
          try { saved = localStorage.getItem(key); } catch { /* storage disabled */ }
          state.subtitleID = preferredSubtitle(state.subtitles, saved);
          const bitmap = () => !!state.subtitles.find(t => t.ID === state.subtitleID)?.Bitmap;
          const subtitleURL = () => state.subtitleID && !bitmap() ? bookURL(item, 'subtitle') + '?track=' + encodeURIComponent(state.subtitleID) : '';
          let player, attempt = 0, software = false;
          const resumeAt = () => progress.value === 100 || (state.duration && position.value >= state.duration) ? 0 : position.value;
          function start(resume, autoplay) {
            let requestedPlay = autoplay;
            const current = ++attempt;
            player?.destroy();
            const active = () => generation === readerGeneration && current === attempt;
            const track = state.audio.find(a => a.ID === state.audioID);
            state.bitmap = bitmap();
            const mode = compatibleVideo.value || state.bitmap || state.tone || (info.Streamed && resume > 0) ? '1' : playbackMode(item.Format, info.Video, track,
              type => document.createElement('video').canPlayType(type));
            state.mode = { '': '直接播放', remux: '无损转封装', audio: '音频转码', 1: '兼容播放' }[mode];
            if (mode === '1') {
              state.mode += ' · ' + (software ? 'CPU' : (info.Encoder || 'cpu').toUpperCase());
              if (state.tone) state.mode += ' · SDR';
            }
            state.streaming = !!mode;
            videoWarning.value = '';
            previewError.value = '';
            const params = new URLSearchParams({ compat: mode, start: resume });
            if (track) params.set('audio', track.ID);
            if (software) params.set('software', '1');
            if (state.tone) params.set('tone', state.hdr);
            if (state.bitmap) {
              params.set('bitmap', state.subtitleID);
              params.set('delay', state.delay);
            }
            const source = mode ? fileURL + '&' + params : fileURL;
            const fallback = code => {
              if (!active()) return;
              if (mode === '1' && !software && info.Encoder && info.Encoder !== 'cpu') {
                software = true;
                nextTick(() => { if (active()) start(resumeAt(), requestedPlay); });
                return;
              }
              if (mode !== '1' && code !== 2) {
                // Metadata preloading can fail before the user has pressed play.
                retryPlayback = requestedPlay;
                compatibleVideo.value = true;
                return;
              }
              previewError.value = mode === '1' ? '兼容播放失败，请检查服务器 FFmpeg 是否可用或正在忙碌。'
                : '视频传输中断，请检查网络和代理的分段请求设置。';
            };
            player = openVideo(videoSource.value, source, fallback, {
              format: item.Format, resume, autoplay, compatible: !!mode, originalDuration: state.duration,
              onNoVideo: () => fallback(4),
              onSubtitleError() { if (active()) videoWarning.value = '字幕加载失败，请切换字幕或检查文件格式。'; },
              onPlay() {
                if (!active()) return;
                requestedPlay = true;
                audio.pause();
              },
              onPosition(seconds, percent, flush) {
                if (!active() || nativeVideoActive) return;
                position.value = seconds;
                // A replay without a known duration must clear the old completion flag.
                progress.value = percent ?? (progress.value === 100 || progress.value === 0 ? 0 : null);
                if (flush && activeReading) savePosition(activeReading);
              },
            });
            player.setSubtitle(subtitleURL(), state.delay);
          }
          readerView = {
            checkpoint() { player?.checkpoint(false); },
            restart(autoplay = player.playing()) { start(resumeAt(), autoplay); },
            seek(seconds) {
              position.value = seconds;
              progress.value = Math.floor(seconds / state.duration * 100);
              if (activeReading) savePosition(activeReading);
              start(seconds, player.playing());
            },
            selectSubtitle() {
              videoWarning.value = '';
              try { localStorage.setItem(key, state.subtitleID); } catch { /* storage disabled */ }
              if (state.bitmap || bitmap()) this.restart();
              else player.setSubtitle(subtitleURL(), state.delay);
            },
            setDelay() {
              if (state.bitmap) this.restart();
              else player.setDelay(state.delay);
            },
            destroy() { attempt++; player?.destroy(); },
          };
          start(resumeAt(), false);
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
            restoreScroll(position.value);
            position.value = Math.round(textReader.value.scrollTop);
            progress.value = textProgress();
          }
        }
        if (generation !== readerGeneration) return;
        previewBusy.value = false;
      }
      const reading = { id, visit, last: jumping || imageFormats.includes(item.Format) ? '' : JSON.stringify(snapshot()), identity: identity.value, navigated: false, since: readingActive() ? performance.now() : null, pending: Promise.resolve() };
      activeReading = reading;
      savePosition(reading);
      reading.timer = setInterval(() => {
        if (readingActive()) savePosition(reading);
      }, 5000);
    } catch (error) {
      if (generation !== readerGeneration) return;
      previewBusy.value = false;
      if (imageFormats.includes(item.Format)) previewError.value = '图片过大或无法解码，请下载原文件查看。';
      else if (videoFormats.includes(item.Format)) previewError.value = error.status ? error.message : '视频播放器加载失败。';
      else previewError.value = error.message || '预览失败。';
    }
  });

  onLogout(() => { flushReading(); return activeReading?.pending; });
  const listeners = [
    [window, 'keydown', markNavigation],
    [window, 'pointerdown', markNavigation],
    [window, 'wheel', markNavigation],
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

  const annotationFrame=index=>readerView?.frame?.(index);
  function sections() {
    if(readerView?.sectionText)return readerView;
    if(chmTitles.value.length)return {titles:chmTitles.value,sectionText:async i=>{
      const html=await (await api(bookURL(book.value,'chapter')+'?index='+i)).json();
      return new DOMParser().parseFromString(html,'text/html').body.textContent;
    }};
    if(configPreview.value?.chunked)return {titles:{length:pageCount.value},sectionText:async i=>(await api(bookURL(book.value,'file')+'?preview=1&page='+i+'&encoding='+encodeURIComponent(detectedEncoding.value))).text()};
    if(csvRows.value)return {titles:{length:csvPageCount.value},sectionText:i=>
      [csvRows.value[0],...csvRows.value.slice(i*csvPageSize+1,(i+1)*csvPageSize+1)].flat().join(''),
      root:()=>document.querySelector('.reader .file-table table'),open:changeCsvPage};
    if(textReader.value)return {titles:{length:1},sectionText:()=>textReader.value.textContent,root:()=>textReader.value,open:()=>{}};
  }
  function fallbackVideo(){
    if(compatibleVideo.value)readerView?.restart?.(true);
    else {retryPlayback=true;compatibleVideo.value=true;}
  }
  return { reachedEnd, prefetchNext, jumpFromLibrary, chmScroll, sections, annotationFrame, fallbackVideo, nativePosition, handoffVideo, mark, jump, markNavigation, pdfStart, pdfPage, zoom, canZoom, paginatedBook, compatibleVideo, videoWarning, videoState, retryVideo, restartVideo, seekVideo, selectAudio, selectSubtitle, delaySubtitle, chmTitles, chmBody, chmReader, followCHMLink, txtEncoding, detectedEncoding, position, progress, pageCount, textReader, proseReader, imageHost, imageSource, videoSource, foliateReader, csvRows, csvPageCount, csvPageRows, configPreview, markdownPreview, imageReady, imageFormats, previewBusy, previewError, setPage, turnProse, changeCsvPage, toggleImageFullscreen, textScroll };
}
