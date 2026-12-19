<script setup>
import ReaderTools from '../components/ReaderTools.vue';
import { videoFormats } from '../lib/media.js';
import { ChevronLeft, ChevronRight, Minus, Plus } from '@lucide/vue';
import { Button } from '@/components/ui/button';
import { Progress } from '@/components/ui/progress';
import { useAppContext } from '../context.js';
import { durationLabel, bookURL } from '../format.js';
import CsvTable from '../components/CsvTable.vue';
import MediaSeek from '../components/MediaSeek.vue';
import MediaActions from '../components/MediaActions.vue';
import PdfReader from '../components/PdfReader.vue';

const {
  reader: { chmScroll, zoom, canZoom, paginatedBook, txtEncoding, detectedEncoding, chmReader, chmTitles, chmBody, followCHMLink, compatibleVideo, videoWarning, videoState, retryVideo, restartVideo, selectSubtitle, seekVideo, selectAudio, delaySubtitle },
  session: { catalog, catalogLoading, catalogError, loadCatalog },
  routing: { book },
  reader: { pdfStart, pdfPage, position, progress, pageCount, textReader, proseReader, foliateReader, imageHost, imageSource, videoSource, csvRows, csvPageCount, csvPageRows, configPreview, markdownPreview, imageReady, imageFormats, previewBusy, previewError, setPage, turnProse, changeCsvPage, toggleImageFullscreen, textScroll },
} = useAppContext();
</script>

<template>
  <main class="reader" :style="canZoom ? { '--reader-zoom': zoom + '%' } : undefined">
    <div v-if="book" class="reader-tools">
      <MediaActions :item="book" compact />
      <ReaderTools :key="book.ID" :item="book" />
      <template v-if="videoFormats.includes(book.Format)">
        <label><input v-model="compatibleVideo" type="checkbox"> 兼容播放</label>
        <label v-if="videoState.hdr" :title="'检测到 ' + videoState.hdr + '，在普通屏幕上建议开启'">
          <input v-model="videoState.tone" type="checkbox" @change="restartVideo"> HDR 转 SDR
        </label>
        <select v-if="videoState.audio.length > 1" aria-label="音轨" :value="videoState.audioID" @change="selectAudio($event.target.value)">
          <option v-for="(track, i) in videoState.audio" :key="track.ID" :value="track.ID">音轨 {{ i+1 }} {{ track.Label }} · {{ track.Codec.toUpperCase() }}</option>
        </select>
        <select v-if="videoState.subtitles.length" aria-label="字幕" :value="videoState.subtitleID" @change="selectSubtitle($event.target.value)">
          <option value="">关闭字幕</option>
          <option v-for="(track, i) in videoState.subtitles" :key="track.ID" :value="track.ID">{{ track.ID.startsWith('f:') ? '外挂' : '内嵌' }} · {{ track.Bitmap ? '图片 · ' : '' }}{{ track.Label || '字幕 '+(i+1) }} ({{ track.Codec.toUpperCase() }})</option>
        </select>
        <label v-if="videoState.subtitleID" class="subtitle-delay">字幕延迟
          <input type="number" min="-60" max="60" step="0.1" v-model="videoState.delayDraft" @change="delaySubtitle"> 秒
        </label>
      </template>
      <select v-if="book.Format === 'txt'" v-model="txtEncoding" aria-label="文本编码">
        <option value="">自动识别{{ !txtEncoding && detectedEncoding ? ` (${detectedEncoding})` : '' }}</option>
        <option value="UTF-8">UTF-8</option>
        <option value="GB18030">GB18030 / GBK / GB2312</option>
        <option value="Big5">Big5（繁体）</option>
        <option value="UTF-16LE">UTF-16 LE</option>
        <option value="UTF-16BE">UTF-16 BE</option>
      </select>
      <div v-if="chmTitles.length" class="reader-pagination chm-pagination">
        <Button variant="outline" size="sm" :disabled="previewBusy || position === 0" @click="turnProse(false)"><ChevronLeft />上一章</Button>
        <select :value="position" :disabled="previewBusy" aria-label="章节目录"
          @change="setPage(Number($event.target.value)); $event.target.value = position">
          <option v-for="(title, index) in chmTitles" :key="index" :value="index">{{ index + 1 }}. {{ title }}</option>
        </select>
        <Button variant="outline" size="sm" :disabled="previewBusy || position + 1 >= pageCount" @click="turnProse(true)">下一章<ChevronRight /></Button>
      </div>
      <div v-else-if="pageCount" class="reader-pagination">
        <Button variant="outline" size="sm" @click="turnProse(false)"><ChevronLeft />上一页</Button>
        <label>{{ ['epub', 'mobi', 'azw', 'azw3', 'fb2'].includes(book.Format) ? '章节' : '页码' }}
          <input type="number" min="1" :max="pageCount" :value="position+1" @change="setPage($event.target.valueAsNumber-1); $event.target.value=position+1">
          <span>/ {{ pageCount }}</span>
        </label>
        <Button variant="outline" size="sm" @click="turnProse(true)">下一页<ChevronRight /></Button>
      </div>
      <div v-if="canZoom && !previewError" class="reader-zoom" role="group" aria-label="阅读缩放">
        <Button variant="ghost" size="icon-sm" aria-label="缩小" title="缩小" :disabled="previewBusy || zoom <= 50" @click="zoom -= 10"><Minus /></Button>
        <Button variant="ghost" size="sm" class="zoom-reset" :disabled="previewBusy" title="恢复至 100%" :aria-label="'当前缩放 ' + zoom + '%，恢复至 100%'" @click="zoom = 100">{{ zoom }}%</Button>
        <Button variant="ghost" size="icon-sm" aria-label="放大" title="放大" :disabled="previewBusy || zoom >= 200" @click="zoom += 10"><Plus /></Button>
      </div>
      <div v-if="csvPageCount" class="reader-pagination">
        <Button variant="outline" size="sm" :disabled="position===0" @click="changeCsvPage(position-1)"><ChevronLeft />上一页</Button>
        <span role="status">第 {{ position+1 }} / {{ csvPageCount }} 页 · {{ csvRows.length-1 }} 行</span>
        <Button variant="outline" size="sm" :disabled="position+1>=csvPageCount" @click="changeCsvPage(position+1)">下一页<ChevronRight /></Button>
      </div>
      <button v-if="imageReady" @click="toggleImageFullscreen">切换全屏</button>
      <div class="reader-status">
        <span v-if="progress!==null && book.Format!=='pdf'">进度 {{ progress }}%</span>
        <span v-if="videoFormats.includes(book.Format)">{{ videoState.mode }} · {{ durationLabel(position * 1000) }}<template v-if="videoState.duration"> / {{ durationLabel(videoState.duration * 1000) }}</template></span>
        <span v-else-if="catalog.reading[book.ID]">已读 {{ durationLabel(catalog.reading[book.ID].DurationMS) }}</span>
      </div>
    </div>
    <MediaSeek v-if="videoState.streaming && videoState.duration && !previewError" :key="book.ID" class="video-seek" aria-label="视频进度"
      :duration="Math.max(0, Math.ceil(videoState.duration)-1)" :position="position" @seek="seekVideo" />
    <Progress v-else-if="progress != null && book?.Format !== 'pdf'" class="h-0.5 shrink-0 rounded-none" :model-value="progress" aria-label="阅读进度" />
    <p v-if="previewBusy" class="reader-message" role="status">正在读取文件…</p>
    <p v-if="previewError" class="reader-message preview-placeholder" role="alert">{{ previewError }} <a v-if="book" :href="bookURL(book,'download')" :download="book.Path.split('/').pop()">下载原文件</a></p>
    <p v-else-if="videoState.probeFailed" class="reader-message" role="status">
      未能读取完整视频信息，时长、音轨或内嵌字幕可能缺失。<button type="button" @click="retryVideo">重新读取</button>
    </p>
    <p v-else-if="videoWarning" class="reader-message" role="status">{{ videoWarning }}</p>
    <PdfReader v-if="book?.Format === 'pdf' && pdfStart?.id === book.ID" :key="pdfStart.generation" :initial-page="pdfStart.page" @page="pdfPage" :src="bookURL(book, 'file')" />
    <div v-if="paginatedBook && !configPreview && !previewError" :key="book.ID" class="book-viewport">
      <div v-if="['epub','txt'].includes(book.Format)" ref="proseReader" class="prose-reader" :aria-label="book.Format.toUpperCase() + ' 阅读器'"></div>
      <div v-else ref="foliateReader" class="foliate-reader" aria-label="电子书阅读器"></div>
    </div>
    <article v-if="markdownPreview" ref="textReader" @scroll.passive="textScroll" class="markdown-reader" v-html="markdownPreview"></article>
    <article v-if="book?.Format === 'chm'" ref="chmReader" class="markdown-reader chm-reader"
      aria-label="CHM 阅读器" @scroll.passive="chmScroll" :inert="previewBusy" @click="followCHMLink">
      <div v-html="chmBody"></div>
    </article>
    <div v-if="configPreview" ref="textReader" class="text-reader config-reader" @scroll.passive="textScroll">
      <div v-if="configPreview.html" v-html="configPreview.html"></div>
      <pre v-else>{{ configPreview.text }}</pre>
    </div>
    <CsvTable v-if="csvRows" :headers="csvRows[0]" :rows="csvPageRows"></CsvTable>
    <div v-if="videoFormats.includes(book?.Format)" v-show="!previewError" :key="book.ID" ref="videoSource" class="video-reader" aria-label="视频播放器"></div>
    <div v-if="imageFormats.includes(book?.Format) && !previewError" :key="book.ID" ref="imageHost" class="image-reader" aria-label="图片查看器">
      <img ref="imageSource" class="image-source" :src="bookURL(book,'file')" :alt="book.Title">
    </div>
    <p v-if="!book && catalogLoading" role="status" class="empty">正在加载书籍…</p>
    <p v-else-if="!book && catalogError" role="alert" class="empty">{{ catalogError }} <button @click="loadCatalog">重试</button></p>
    <p v-else-if="!book" class="empty">找不到可阅读的内容</p>
  </main>
</template>
