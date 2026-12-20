import { android, client, listen, send } from '../platform/index.js';
import { audioMode } from '../lib/media.js';
import { computed, onUnmounted, ref, watch } from 'vue';

export function clock(seconds) {
  const n = Math.max(0, Math.floor(seconds || 0));
  const pad = v => String(v).padStart(2, '0');
  return (n >= 3600 ? Math.floor(n / 3600) + ':' : '') + pad(Math.floor(n / 60) % 60) + ':' + pad(n % 60);
}

export function useAudio({ api, notice, signed, onLogout, catalog, sync, identity }) {
  const element = ref(null), current = ref(null), playing = ref(false);
  const time = ref(0), duration = ref(0), rate = ref(1), mode = ref('order'), sleep = ref(0);
  const index = ref(0), total = ref(0), queue = ref([]), start = ref(0), queueOpen = ref(false);
  const queueSize = computed(() => catalog.value.pageSizes?.Audio ?? 50);
  const error = ref(''), retryAvailable = ref(false);
  let filter = {}, revision = 0, queueRevision = 0, timer, lastSave = 0, lastWrite = Promise.resolve();
  async function list(params, signal) {
    const response = await api('/api/audio?' + new URLSearchParams({ kind: 'music', ...params }), 'GET', undefined, false, signal);
    return response.json();
  }
  const quality = ref('auto'), output = ref('');
  let sourceVersion = 0, offsetSeconds = 0, loading = false, atEnd = false, probe;
  const native = computed(() => android && identity.value?.nativeAudio && sync.supported());
  const nativeConflict = ref(null), localQueue = ref(false);
  listen('localQueue', state => {
    if (!signed.value || state.reader !== identity.value.readerKey || !localQueue.value) return;
    queue.value = state.items;
    start.value = state.start;
  });
  let visit;
  function command(action, data = {}) {
    send('audio', { action, reader: identity.value?.readerKey, ...data });
  }
  function pause() {
    if (native.value) command('pause');
    else element.value?.pause();
  }
  const resumeQueue=ref(null);
  let activeSnapshot, pendingSnapshot, remembered='';
  const queueKey=()=> 'wackybooks:shelf:'+identity.value?.readerKey+':stream';
  watch(signed,active=>{
    resumeQueue.value=null;
    activeSnapshot=pendingSnapshot=null;
    remembered='';
    if(!active||!native.value)return;
    try{resumeQueue.value=JSON.parse(localStorage.getItem(queueKey()));}catch{}
  });
  function rememberQueue(saved){
    const raw=JSON.stringify(saved);
    if(remembered!==raw){try{localStorage.setItem(queueKey(),raw);}catch{}remembered=raw;resumeQueue.value=saved;}
  }
  function restoreQueue(){
    const saved=resumeQueue.value;if(!saved || !signed.value)return;
    rate.value=saved.rate;mode.value=saved.mode;
    if(saved.snapshot?.ids?.length && native.value && client.audioQueueSnapshot && identity.value?.audioQueueSnapshot){
      return select(saved.filter,saved.index,saved.id,saved.snapshot);
    }
    select(saved.filter,saved.index,saved.id);
  }
  listen('audioState', state => {
    if (!signed.value || !native.value || state.reader !== identity.value.readerKey) return;
    if(pendingSnapshot && state.snapshot!==pendingSnapshot)return;
    pendingSnapshot=null;
    if (current.value?.ID !== state.item.ID) current.value = state.item;
    localQueue.value = !!state.offlineQueue;
    if (state.mode && state.mode !== mode.value) mode.value = state.mode;
    if (state.rate && state.rate !== rate.value) rate.value = state.rate;
    filter = Object.fromEntries(new URLSearchParams(state.filter));
    if(!state.offlineQueue){
      const known=activeSnapshot?.tag===state.snapshot?activeSnapshot:resumeQueue.value?.snapshot;
      if(!state.snapshot||known?.tag===state.snapshot){
        activeSnapshot=state.snapshot?known:null;
        rememberQueue({id:state.item.ID,title:state.item.Title,index:state.index,filter,rate:state.rate,mode:state.mode,snapshot:activeSnapshot});
      }
    }
    index.value = state.index;
    total.value = state.total;
    time.value = state.position;
    duration.value = state.duration;
    playing.value = state.playing;
    output.value = state.output;
    error.value = state.error;
    retryAvailable.value=!!state.retryAvailable;
    nativeConflict.value = state.conflict && {...state.conflict, versionChanged: state.conflictVersionChanged};
    if (!state.sleeping) sleep.value = 0;
  });
  function save() {
    if (native.value || (sync.supported() && !visit)) return;
    const el = element.value;
    if (!signed.value || !current.value || !el || !duration.value || loading || el.readyState < 1) return lastWrite;
    return savePosition(el.ended ? duration.value : Math.min(duration.value, offsetSeconds + el.currentTime));
  }
  function savePosition(seconds) {
    const id = current.value.ID;
    const body = { Position: seconds, Duration: duration.value };
    lastSave = Date.now();
    if (visit) {
      if (visit.record.Position === seconds && !visit.next && !visit.pending) return;
      return sync.save(visit, body);
    }
    lastWrite = lastWrite.then(() => {
      if (signed.value) return api('/api/audio/progress?id=' + id, 'POST', body, true);
    }).catch(e => { if (signed.value) notice.value = '保存播放进度失败：' + e.message; });
    return lastWrite;
  }
  function update() {
    if (loading || atEnd || !current.value || !element.value.readyState) return;
    const seconds = offsetSeconds + element.value.currentTime;
    time.value = duration.value ? Math.min(duration.value, seconds) : seconds;
    if (playing.value && Date.now() - lastSave >= 5000) save();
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
    if (native.value) return command('seek', { value });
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
    if (native.value) return command('play');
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
  watch(mode, value => { if (native.value) command('mode', { value }); });
  watch(quality, () => {
    if (native.value) return command('quality', { value: quality.value });
    if (current.value) loadSource(time.value, !element.value.paused || !!error.value);
  });
  async function showQueue(offset = Math.floor(index.value / queueSize.value) * queueSize.value) {
    const token = ++queueRevision;
    if (localQueue.value) return command('queue', { offset, limit: queueSize.value });
    try {
      if (activeSnapshot) {
        const ids=activeSnapshot.ids.slice(offset,offset+queueSize.value);
        const pages=[];
        for(let i=0;i<ids.length;i+=100)pages.push(list({ view:'tracks', ids:ids.slice(i,i+100).join(',') }));
        const items=(await Promise.all(pages)).flatMap(result=>result.items);
        if(token!==queueRevision)return;
        queue.value=ids.map((id,i)=>items[i]??{ID:id,Title:'已移除或无权访问',unavailable:true});
        start.value=offset;
        total.value=activeSnapshot.ids.length;
        return;
      }
      const result = await list({ ...filter, view: 'tracks', offset, limit: queueSize.value });
      if (token !== queueRevision) return;
      queue.value = result.items;
      start.value = offset;
      total.value = result.total;
    } catch (e) { if (token === queueRevision) notice.value = e.message; }
  }
  async function select(params, offset = 0, locate = '', savedSnapshot = null) {
    const token = ++revision;
    try {
      const query = { ...params, view: 'tracks', offset, limit: 1 };
      if (locate) query.locate = locate;
      let snapshot, result;
      if(native.value && client.audioQueueSnapshot && identity.value?.audioQueueSnapshot){
        if(savedSnapshot){
          snapshot=savedSnapshot;
          offset=locate?snapshot.ids.indexOf(Number(locate)):offset;
        }else{
          const saved=await list({...query,snapshot:1});
          offset=saved.index;
          snapshot={ids:saved.ids,tag:Date.now().toString(36)+'-'+Math.random().toString(36).slice(2)};
          if(saved.truncated)notice.value='本次播放队列最多保存 10000 首，可从其他位置重新开始';
        }
        const id=snapshot.ids[offset];
        if(!id)throw new Error('队列位置已失效');
        result={...await list({view:'tracks',ids:id}),offset,total:snapshot.ids.length};
        if(savedSnapshot && !result.items[0]) {
          const order=[...snapshot.ids.slice(offset+1).map((_,i)=>offset+1+i),
            ...snapshot.ids.slice(0,offset).map((_,i)=>offset-1-i)];
          for(let i=0;i<order.length&&!result.items[0];i+=100) {
            if(token!==revision || !signed.value)return;
            const slots=order.slice(i,i+100);
            const {items}=await list({view:'tracks',ids:slots.map(n=>snapshot.ids[n]).join(',')});
            const first=items.findIndex(Boolean);
            if(first>=0){result.offset=slots[first];result.items=[items[first]];}
          }
        }
      }else result=await list(query);
      if (token !== revision || !signed.value) return;
      const item = result.items[0];
      if (!item) throw new Error('曲目已移除或无权访问');
      if (native.value) {
        const record = await (await api('/api/progress?kind=track&id=' + item.ID)).json();
        if (token !== revision || !signed.value) return;
        localQueue.value = false;
        filter = { ...params };
        current.value = item;
        index.value = result.offset;
        total.value = result.total;
        activeSnapshot=snapshot??null;
        pendingSnapshot=snapshot?.tag;
        if(snapshot)rememberQueue({ id:item.ID,title:item.Title,index:result.offset,filter,rate:rate.value,mode:mode.value,snapshot });
        command('load', { item, record, filter: new URLSearchParams(params).toString(), index: result.offset,
          total: result.total, rate: rate.value, quality: quality.value, mode: mode.value,
          ...(snapshot?{snapshot:snapshot.tag,ids:snapshot.ids}:{}) });
        if (queueOpen.value) showQueue();
        return;
      }
      const opened = await sync.open('track', item, () => {
        if (current.value?.ID !== item.ID) return;
        close();
        select(params, offset, locate);
      });
      if (token !== revision || !signed.value) { sync.close(opened); return; }
      if (opened) {
        item.Position = opened.record.Position;
        item.Duration = opened.record.Duration;
        opened.snapshot = () => ({ Position: time.value, Duration: duration.value });
      }
      const el = element.value;
      if (!opened && current.value?.ID === item.ID && !atEnd && !el.ended && !el.error) {
        item.Position = time.value;
        item.Duration = duration.value;
      }
      save();
      sync.close(visit);
      visit = opened;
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
    if (native.value) return command('step', { delta });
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
    if (native.value) command('close');
    nativeConflict.value = null;
    activeSnapshot = pendingSnapshot = null;
    retryAvailable.value=false;
    const written = save();
    sync.close(visit);
    visit = null;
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
    if (native.value) return command('sleep', { value: minutes });
    if (minutes) timer = setTimeout(() => { ++revision; element.value?.pause(); sleep.value = 0; }, minutes * 60000);
  });
  watch(queueSize, () => { if (queueOpen.value) showQueue(); });
  watch(rate, speed => { if (native.value) return command('rate', { value: speed }); if (element.value) element.value.playbackRate = speed; });
  watch(signed, active => { if (!active) { close(); mode.value = 'order'; rate.value = 1; } });
  onLogout(async ()=>{
    await close();
  });
  listen('background', () => { if (native.value) command('flush'); });
  window.addEventListener('pagehide', save);
  onUnmounted(() => { clearTimeout(timer); window.removeEventListener('pagehide', save); });
  return { resumeQueue,restoreQueue,pause, localQueue, nativeConflict, command, element, current, quality, output, playing, time, duration, rate, mode, sleep, index, total, queue, start, queueOpen, queueSize, error, retryAvailable,
    list, select, playAlbumFrom, step, showQueue, jump: offset => localQueue.value || activeSnapshot ? command('jump', { index: offset }) : select(filter, offset), close, seek, ready, update, paused, ended, failed, play };
}
