import { audioMode } from '../lib/media.js';
import { computed, onUnmounted, ref, watch } from 'vue';

export function clock(seconds) {
  const n = Math.max(0, Math.floor(seconds || 0));
  const pad = v => String(v).padStart(2, '0');
  return (n >= 3600 ? Math.floor(n / 3600) + ':' : '') + pad(Math.floor(n / 60) % 60) + ':' + pad(n % 60);
}

export function useAudio({ api, notice, signed, onLogout, catalog }) {
  const element = ref(null), current = ref(null), playing = ref(false);
  const time = ref(0), duration = ref(0), rate = ref(1), mode = ref('order'), sleep = ref(0);
  const index = ref(0), total = ref(0), queue = ref([]), start = ref(0), queueOpen = ref(false);
  const queueSize = computed(() => catalog.value.pageSizes?.Audio ?? 50);
  const error = ref('');
  let filter = {}, revision = 0, queueRevision = 0, timer, lastSave = 0, lastWrite = Promise.resolve();
  async function list(params, signal) {
    const response = await api('/api/audio?' + new URLSearchParams({ kind: 'music', ...params }), 'GET', undefined, false, signal);
    return response.json();
  }
  const quality = ref('auto'), output = ref('');
  let sourceVersion = 0, offsetSeconds = 0, loading = false, atEnd = false, probe;
  function save() {
    const el = element.value;
    if (!signed.value || !current.value || !el || !duration.value || loading || el.readyState < 1) return lastWrite;
    return savePosition(el.ended ? duration.value : Math.min(duration.value, offsetSeconds + el.currentTime));
  }
  function savePosition(seconds) {
    const id = current.value.ID;
    const body = { Position: seconds, Duration: duration.value };
    lastSave = Date.now();
    lastWrite = lastWrite.then(() => {
      if (signed.value) return api('/api/audio/progress?id=' + id, 'POST', body, true);
    }).catch(e => { if (signed.value) notice.value = '保存播放进度失败：' + e.message; });
    return lastWrite;
  }
  function update() {
    if (loading || atEnd || !current.value || !element.value.readyState) return;
    const seconds = offsetSeconds + element.value.currentTime;
    time.value = duration.value ? Math.min(duration.value, seconds) : seconds;
    if (playing.value && Date.now() - lastSave >= 15000) save();
  }
  function ready() {
    const el = element.value;
    if (!current.value || !el.readyState || !output.value) return;
    if (output.value === 'direct') {
      if (Number.isFinite(el.duration) && el.duration > 0) duration.value = el.duration;
      if (time.value && time.value < duration.value) el.currentTime = time.value;
    }
    loading = false;
    el.playbackRate = rate.value;
  }
  function seek(value) {
    if (!duration.value || !output.value || !Number.isFinite(value)) return;
    const seconds = Math.max(0, Math.min(value, duration.value));
    const el = element.value;
    time.value = seconds;
    if (el.paused && seconds < duration.value) savePosition(seconds);
    if (output.value === 'direct' && !atEnd && seconds < duration.value) el.currentTime = seconds;
    else loadSource(seconds, !el.paused, output.value);
  }
  function chooseMode(failed) {
    return audioMode(current.value, quality.value, type => element.value.canPlayType(type), failed);
  }
  async function loadSource(seconds, autoplay, mode = chooseMode()) {
    const token = ++sourceVersion;
    probe?.abort();
    const el = element.value, item = current.value;
    loading = true;
    atEnd = false;
    playing.value = false;
    output.value = error.value = '';
    el.pause();
    el.removeAttribute('src');
    el.load();
    const url = '/api/audio/file?id=' + item.ID;
    time.value = seconds;
    if (mode !== 'direct' && (!duration.value || !item.Codec) && !item.probed) {
      probe = new AbortController();
      try {
        const info = await (await api(url + '&info=1', 'GET', undefined, false, probe.signal)).json();
        if (token !== sourceVersion) return;
        item.probed = true;
        item.Codec = info.Codec;
        duration.value = info.Seconds || duration.value;
        if (mode === 'mp3' && quality.value === 'auto' && chooseMode('direct') === 'flac') mode = 'flac';
      } catch (e) {
        if (token !== sourceVersion || !signed.value) return;
        error.value = e.message;
        loading = false;
        return;
      }
    }
    output.value = mode;
    if (duration.value && seconds >= duration.value) {
      time.value = duration.value;
      atEnd = true;
      loading = false;
      await savePosition(duration.value);
      if (autoplay && token === sourceVersion && atEnd) step(1, true);
      return;
    }
    offsetSeconds = mode === 'direct' ? 0 : seconds;
    el.src = mode === 'direct' ? url : url + '&compat=' + mode + '&start=' + seconds.toFixed(3);
    if (autoplay) play();
  }
  function failed() {
    const el = element.value;
    if (!current.value || !el?.error || !output.value) return;
    if (quality.value === 'auto' && output.value !== 'mp3' && [3, 4].includes(el.error.code)) {
      loadSource(time.value, true, chooseMode(output.value));
      return;
    }
    loading = playing.value = false;
    error.value = '音频播放失败，请切换输出格式，或检查服务器 FFmpeg 是否可用及转码是否繁忙。';
  }
  function play() {
    const el = element.value;
    if (!output.value) {
      if (!loading && current.value) loadSource(time.value, true);
      return;
    }
    if (atEnd || el.ended || el.error) {
      loadSource(atEnd || el.ended ? 0 : time.value, true, output.value);
      return;
    }
    error.value = '';
    const token = sourceVersion;
    el.play().catch(e => {
      if (token !== sourceVersion) return;
      if (e.name === 'NotAllowedError') error.value = '浏览器已暂停自动播放，请点击播放。';
    });
  }
  function paused() {
    if (!element.value.paused) return;
    playing.value = false;
    if (!element.value.ended && !atEnd) save();
  }
  watch(quality, () => {
    if (current.value) loadSource(time.value, !element.value.paused || !!error.value);
  });
  async function showQueue(offset = Math.floor(index.value / queueSize.value) * queueSize.value) {
    const token = ++queueRevision;
    try {
      const result = await list({ ...filter, view: 'tracks', offset, limit: queueSize.value });
      if (token !== queueRevision) return;
      queue.value = result.items;
      start.value = offset;
      total.value = result.total;
    } catch (e) { if (token === queueRevision) notice.value = e.message; }
  }
  async function select(params, offset = 0, locate = '') {
    const token = ++revision;
    try {
      const query = { ...params, view: 'tracks', offset, limit: 1 };
      if (locate) query.locate = locate;
      const result = await list(query);
      if (token !== revision || !signed.value) return;
      const item = result.items[0];
      if (!item) throw new Error('播放列表已变化，请刷新');
      const el = element.value;
      if (current.value?.ID === item.ID && !atEnd && !el.ended && !el.error) {
        item.Position = time.value;
        item.Duration = duration.value;
      }
      save();
      filter = { ...params };
      current.value = item;
      index.value = result.offset;
      total.value = result.total;
      duration.value = item.Seconds || item.Duration || 0;
      lastSave = Date.now();
      const completed = item.Duration > 0 && item.Position >= item.Duration;
      loadSource(!completed && item.Position < duration.value ? item.Position : 0, true);
      if (queueOpen.value) showQueue();
    } catch (e) { if (token === revision) notice.value = e.message; }
  }
  function playAlbumFrom(t) {
    return select({ library: t.Library, album: t.Album }, 0, t.ID);
  }
  function step(delta, automatic = false) {
    let next = index.value + delta;
    if (automatic && mode.value === 'one') { loadSource(0, true, output.value); return; }
    if (mode.value === 'random' && total.value > 1) next = (index.value + 1 + Math.floor(Math.random() * (total.value - 1))) % total.value;
    if (next < 0 || next >= total.value) {
      if (mode.value !== 'loop' && mode.value !== 'random') return;
      next = (next + total.value) % total.value;
    }
    select(filter, next);
  }
  async function ended() {
    if (loading || !current.value || !element.value?.ended) return;
    const token = revision, source = sourceVersion;
    atEnd = true;
    if (duration.value) time.value = duration.value;
    await save();
    if (token === revision && source === sourceVersion && element.value?.ended) step(1, true);
  }
  function close() {
    ++revision;
    ++queueRevision;
    const written = save();
    ++sourceVersion;
    probe?.abort();
    loading = false;
    output.value = '';
    current.value = null;
    queueOpen.value = playing.value = false;
    queue.value = [];
    sleep.value = 0;
    if (element.value) {
      element.value.pause();
      element.value.removeAttribute('src');
      element.value.load();
    }
    return written;
  }
  watch(sleep, minutes => {
    clearTimeout(timer);
    if (minutes) timer = setTimeout(() => { ++revision; element.value?.pause(); sleep.value = 0; }, minutes * 60000);
  });
  watch(queueSize, () => { if (queueOpen.value) showQueue(); });
  watch(rate, speed => { if (element.value) element.value.playbackRate = speed; });
  watch(signed, active => { if (!active) { close(); mode.value = 'order'; rate.value = 1; } });
  onLogout(close);
  window.addEventListener('pagehide', save);
  onUnmounted(() => { clearTimeout(timer); window.removeEventListener('pagehide', save); });
  return { element, current, quality, output, playing, time, duration, rate, mode, sleep, index, total, queue, start, queueOpen, queueSize, error,
    list, select, playAlbumFrom, step, showQueue, jump: offset => select(filter, offset), close, seek, ready, update, paused, ended, failed, play };
}
