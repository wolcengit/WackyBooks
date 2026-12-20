<script setup>
import { ListMusic, Play, Pause, SkipBack, SkipForward, RotateCcw, RotateCw, X, Download, Timer } from '@lucide/vue';
import { useAppContext } from '../context.js';
import { ref, watch } from 'vue';
import { clock } from '../composables/useAudio.js';
import MediaSeek from './MediaSeek.vue';
import AudioArt from './AudioArt.vue';
import MediaActions from './MediaActions.vue';
const { audio, session } = useAppContext();
const { element, current, playing, time, duration, rate, mode, sleep, index, total, queue, start, queueOpen, queueSize, error, quality, output } = audio;
const history=ref(null);
watch(current,()=>{history.value=null;});
async function loadHistory(){
  if(history.value){history.value=null;return;}
  const item=current.value;
  try{
    const result=await (await session.api('/api/progress?kind=track&history=1&id='+item.ID)).json();
    if(item===current.value)history.value=result;
  }catch(e){session.notice.value=e.message;}
}
function toggleQueue() {
  history.value=null;
  queueOpen.value = !queueOpen.value;
  if (queueOpen.value) audio.showQueue();
}
</script>
<template>
  <audio ref="element" preload="none" @loadedmetadata="audio.ready" @timeupdate="audio.update" @playing="playing=true" @pause="audio.paused" @ended="audio.ended" @error="audio.failed" />
  <footer v-if="current" class="player" aria-label="音频播放器">
    <section v-if="queueOpen" class="queue" aria-label="播放队列">
      <div class="tools"><strong>播放队列 · {{ index + 1 }} / {{ total }}</strong>
        <button :disabled="!start" @click="audio.showQueue(start - queueSize)" title="上一页">上一页</button>
        <button :disabled="start + queueSize>=total" @click="audio.showQueue(start + queueSize)" title="下一页">下一页</button>
        <button @click="toggleQueue" title="收起队列"><X /></button>
      </div>
      <button v-if="session.identity.value?.offlineSync && !audio.localQueue.value" @click="loadHistory">{{ history?'返回队列':'收听历史' }}</button>
      <template v-if="history">
        <p v-if="!history.length">暂无收听历史</p>
        <div v-for="h in history" :key="h.Revision" class="queue-row">
          <button @click="audio.seek(h.Position);toggleQueue()">{{ clock(h.Position) }} · {{ h.Device }} · {{ new Date(h.Opened).toLocaleString() }}</button>
        </div>
      </template>
      <div v-else v-for="(t,i) in queue" :key="t.ID" class="queue-row" :class="{ selected:t.ID===current.ID }">
        <button :disabled="t.unavailable" @click="audio.jump(start+i)"><span>{{ start+i+1 }}. {{ t.Title }} · {{ t.Artist }}</span></button>
        <MediaActions v-if="!t.unavailable" :item="t" compact />
      </div>
    </section>
    <div v-if="audio.nativeConflict.value" class="error" role="alert">
      <span v-if="audio.nativeConflict.value.versionChanged">音频文件已更新，旧版停在 {{ clock(time) }}。加载新版后可拖动到相应位置。</span>
      <span v-else>{{ audio.nativeConflict.value.Device || '其他设备' }}已播放到 {{ clock(audio.nativeConflict.value.Position) }}</span>
      <button @click="audio.command('resolve', { keep: false })">跳到最新</button>
      <button v-if="!audio.nativeConflict.value.versionChanged" @click="audio.command('resolve', { keep: true })">保留当前位置</button>
    </div>
    <div v-if="error" class="error" role="alert">{{ error }} <button v-if="audio.retryAvailable.value" @click="audio.command('retry')">重试播放</button> <a :href="'/api/audio/file?download&id='+current.ID" download>下载原文件</a></div>
    <div class="now"><AudioArt :id="current.Cover && current.ID" /><div><strong>{{ current.Title }}</strong><small>{{ current.Artist }} · {{ current.Album }}</small>
      <small class="signal" role="status">{{ current.Cue ? 'CUE · ' : '' }}{{ current.Format.toUpperCase() }} · {{ output === 'direct' ? (current.Codec === 'midi' ? '合成播放' : '直放') : output ? '转为 '+output.toUpperCase() : '准备中' }}</small></div><MediaActions :item="current" compact /></div>
    <div class="transport">
      <button title="上一首" aria-label="上一首" :disabled="!index && ['order','one'].includes(mode)" @click="audio.step(-1)"><SkipBack /></button>
      <button title="后退 15 秒" aria-label="后退 15 秒" @click="audio.seek(time-15)"><RotateCcw /></button>
      <button class="primary" :title="playing?'暂停':'播放'" :aria-label="playing?'暂停':'播放'" @click="playing ? audio.pause() : audio.play()"><Pause v-if="playing" /><Play v-else /></button>
      <button title="前进 15 秒" aria-label="前进 15 秒" @click="audio.seek(time+15)"><RotateCw /></button>
      <button title="下一首" aria-label="下一首" :disabled="index+1>=total && ['order','one'].includes(mode)" @click="audio.step(1)"><SkipForward /></button>
    </div>
    <div class="timeline"><span>{{ clock(time) }}</span><MediaSeek :key="current.ID" :duration="duration" :position="time" step="0.1" aria-label="播放进度" @seek="audio.seek" /><span>{{ clock(duration) }}</span></div>
    <div class="tools">
      <select v-if="!audio.localQueue.value" v-model="quality" aria-label="音频输出" title="自动优先直放，可强制转换为 FLAC 或 MP3">
        <option value="auto">自动</option><option value="flac">FLAC</option><option value="mp3">MP3</option>
      </select>
      <select v-model="mode" aria-label="播放模式"><option value="order">顺序</option><option value="random">随机</option><option value="loop">列表循环</option><option value="one">单曲循环</option></select>
      <select v-model.number="rate" aria-label="倍速"><option v-for="v in [0.5,0.75,1,1.25,1.5,1.75,2,2.5,3]" :key="v" :value="v">{{ v }}×</option></select>
      <label><Timer /><select v-model.number="sleep" aria-label="定时关闭"><option :value="0">定时</option><option v-for="v in [5,15,30,45,60,90]" :key="v" :value="v">{{ v }} 分</option></select></label>
      <button :aria-expanded="queueOpen" aria-label="播放队列" title="播放队列" @click="toggleQueue"><ListMusic /></button>
      <a :href="'/api/audio/file?download&id='+current.ID" download aria-label="下载音频" title="下载音频"><Download /></a>
      <button title="关闭播放器" aria-label="关闭播放器" @click="audio.close"><X /></button>
    </div>
  </footer>
</template>
<style scoped>
:global(.layout.has-audio) { padding-bottom:160px; }
:global(#app:has(.reader) > .layout.has-audio) { padding-bottom:0; }
:global(#app:has(.reader) > .player) { position:relative; flex:none; }
.player { position:fixed; bottom:0; inset-inline:0; z-index:6; background:var(--panel); border-top:1px solid var(--line); box-shadow:0 -4px 22px #18251c0c; padding:10px 3% calc(10px + env(safe-area-inset-bottom)); display:grid; grid-template-columns:minmax(0,1fr) minmax(240px,1.4fr) minmax(405px,1fr); align-items:center; gap:0 20px; }
.player button, .tools a { display:inline-flex; align-items:center; justify-content:center; padding:5px; min-width:32px; border:none; }
.player svg { width:18px; height:18px; }
.player .error { grid-column:1/-1; text-align:center; font-size:13px; }
.error a { text-decoration:underline; }
.now { display:grid; grid-template-columns:52px minmax(0,1fr) auto; gap:12px; align-items:center; grid-row:span 2; }
.now strong,.now small,.queue span { display:block; white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
.now small,.timeline { color:var(--muted); }
.now .signal { color:var(--accent); font-size:11px; font-weight:600; }
.tools,.transport,.timeline,.tools label { display:flex; align-items:center; justify-content:center; gap:4px; }
.transport .primary { border-radius:50%; width:38px; height:38px; background:var(--accent); }
.timeline { font-size:12px; font-variant-numeric:tabular-nums; grid-column:2; gap:10px; }
.timeline input[type=range] { min-height:24px; padding:0; margin:0; accent-color:var(--accent); }
.player>.tools { grid-column:3; grid-row:span 2; align-self:center; }
.player { grid-auto-flow:column; grid-template-rows:auto auto; }
.player:has(.error) { grid-template-rows:auto auto auto; }
.tools select { font-size:13px; padding:4px 0; border:0; }
.queue { position:absolute; bottom:100%; right:2%; width:min(410px,96%); background:var(--panel); box-shadow:var(--shadow-floating); max-height:50dvh; overflow:auto; padding:0 12px 12px; border:1px solid var(--line); border-radius:8px; }
.queue .tools { position:sticky; top:0; padding:8px 0; background:var(--panel); justify-content:space-between; }
.queue-row { display:flex; align-items:center; }
.queue-row>button { flex:1; min-width:0; justify-content:flex-start; background:none; }
.selected { background:var(--active); color:var(--accent-dark); }
@media(max-width:1020px) {
  .player,.player:has(.error) { grid-template-columns:minmax(0,1fr) auto; grid-auto-flow:row; grid-template-rows:auto; gap:4px 8px; padding-inline:10px; }
  .now { grid-template-columns:36px minmax(0,1fr) auto; gap:6px; grid-row:auto; font-size:13px; }
  .timeline,.player>.tools { grid-column:1/-1; grid-row:auto; }
  .player>.tools { justify-content:space-evenly; flex-wrap:wrap; }
  .tools label svg { display:none; }
  .transport { gap:0; }
  :global(.layout.has-audio) { padding-bottom:210px; }
}
@media(max-width:480px) {
  .now { grid-template-columns:minmax(0,1fr) auto; }
  .now .audio-art { display:none; }
  .player>.tools { gap:0; }
  .tools select { padding-inline:0; }
}
@media(min-width:560px) and (max-width:799px) and (max-height:500px) {
  .player,.player:has(.error) { grid-template-columns:minmax(0,1fr) auto; padding-block:4px; }
  .player>.tools { grid-column:2; }
  .timeline { grid-column:1; }
}
@media(min-width:800px) and (max-width:1020px) and (max-height:500px) {
  .player,.player:has(.error) { grid-template-columns:minmax(0,1fr) auto auto; padding-block:4px; }
  .player>.tools { grid-column:3; grid-row:1; flex-wrap:nowrap; }
  .player:has(.error)>.tools { grid-row:2; }
  .timeline { grid-row:2; }
  .player:has(.error) .timeline { grid-row:3; }
  .now { grid-template-columns:minmax(0,1fr) auto; }
  .now .audio-art { display:none; }
}
</style>
