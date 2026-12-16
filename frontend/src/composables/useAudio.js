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
    const response = await api('/api/audio?' + new URLSearchParams(params), 'GET', undefined, false, signal);
    return response.json();
  }
  function save() {
    const el = element.value;
    if (!signed.value || !current.value || !el || !Number.isFinite(el.duration) || !el.duration || el.readyState < 1) return lastWrite;
    const id = current.value.ID;
    const body = { Position: el.ended ? el.duration : el.currentTime, Duration: el.duration };
    lastSave = Date.now();
    lastWrite = lastWrite.then(() => {
      if (signed.value) return api('/api/audio/progress?id=' + id, 'POST', body, true);
    }).catch(e => { if (signed.value) notice.value = '保存播放进度失败：' + e.message; });
    return lastWrite;
  }
  function update() {
    time.value = element.value.currentTime;
    if (playing.value && Date.now() - lastSave >= 15000) save();
  }
  function ready() {
    const el = element.value;
    if (!current.value || !el.readyState) return;
    duration.value = Number.isFinite(el.duration) ? el.duration : 0;
    const resume = current.value.Position;
    if (resume > 0 && resume < duration.value && resume !== current.value.Duration) el.currentTime = resume;
    el.playbackRate = rate.value;
  }
  function seek(value) {
    if (duration.value) element.value.currentTime = Math.min(duration.value, Math.max(0, value));
  }
  function failed() {
    if (current.value && element.value?.error) error.value = '音频无法播放，请检查文件、访问权限或浏览器编码支持。';
  }
  function play() {
    const el = element.value;
    error.value = '';
    if (el.error) el.load();
    el.play().catch(e => {
      if (e.name === 'NotAllowedError') error.value = '浏览器已暂停自动播放，请点击播放。';
      else if (e.name !== 'AbortError') failed();
    });
  }
  function paused() {
    playing.value = false;
    if (!element.value.ended) save();
  }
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
      if (current.value?.ID === item.ID && !el.ended && !el.error) {
        item.Position = el.currentTime;
      }
      save();
      filter = { ...params };
      current.value = item;
      index.value = result.offset;
      total.value = result.total;
      time.value = duration.value = 0;
      lastSave = Date.now();
      el.src = '/api/audio/file?id=' + item.ID;
      play();
      if (queueOpen.value) showQueue();
    } catch (e) { if (token === revision) notice.value = e.message; }
  }
  function playWork(t) {
    return select({ kind: t.Kind, library: t.Library, album: t.Album }, 0, t.ID);
  }
  function step(delta, automatic = false) {
    let next = index.value + delta;
    if (automatic && mode.value === 'one') { seek(0); play(); return; }
    if (mode.value === 'random' && total.value > 1) next = (index.value + 1 + Math.floor(Math.random() * (total.value - 1))) % total.value;
    if (next < 0 || next >= total.value) {
      if (mode.value !== 'loop' && mode.value !== 'random') return;
      next = (next + total.value) % total.value;
    }
    select(filter, next);
  }
  async function ended() {
    const token = revision;
    await save();
    if (token === revision && element.value?.ended) step(1, true);
  }
  function close() {
    ++revision;
    ++queueRevision;
    const written = save();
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
  return { element, current, playing, time, duration, rate, mode, sleep, index, total, queue, start, queueOpen, queueSize, error,
    list, select, playWork, step, showQueue, jump: offset => select(filter, offset), close, seek, ready, update, paused, ended, failed, play };
}
