<script setup>
import { useAppContext } from '../context.js';
import { durationLabel, bookURL } from '../format.js';
import CsvTable from '../components/CsvTable.vue';
import MediaActions from '../components/MediaActions.vue';

const {
  reader: { txtEncoding, detectedEncoding, chmReader, chmTitles, chmBody, followCHMLink, compatibleVideo, videoWarning },
  session: { catalog, catalogLoading, catalogError, loadCatalog },
  routing: { book },
  reader: { position, progress, pageCount, textReader, proseReader, foliateReader, pdfFrame, imageHost, imageSource, videoSource, csvRows, csvPageCount, csvPageRows, configPreview, markdownPreview, imageReady, imageFormats, previewBusy, previewError, setPage, turnProse, changeCsvPage, toggleImageFullscreen, textScroll },
} = useAppContext();
</script>

<template>
  <main class="reader">
    <div v-if="book" class="reader-tools">
      <MediaActions :item="book" compact />
      <label v-if="book.Format === 'mp4'"><input v-model="compatibleVideo" type="checkbox"> 兼容播放</label>
      <select v-if="book.Format === 'txt'" v-model="txtEncoding" aria-label="文本编码">
        <option value="">自动识别{{ !txtEncoding && detectedEncoding ? ` (${detectedEncoding})` : '' }}</option>
        <option value="UTF-8">UTF-8</option>
        <option value="GB18030">GB18030 / GBK / GB2312</option>
        <option value="Big5">Big5（繁体）</option>
        <option value="UTF-16LE">UTF-16 LE</option>
        <option value="UTF-16BE">UTF-16 BE</option>
      </select>
      <div v-if="chmTitles.length" class="reader-pagination chm-pagination">
        <button :disabled="previewBusy || position === 0" @click="turnProse(false)">← 上一章</button>
        <select :value="position" :disabled="previewBusy" aria-label="章节目录"
          @change="setPage(Number($event.target.value)); $event.target.value = position">
          <option v-for="(title, index) in chmTitles" :key="index" :value="index">{{ index + 1 }}. {{ title }}</option>
        </select>
        <button :disabled="previewBusy || position + 1 >= pageCount" @click="turnProse(true)">下一章 →</button>
      </div>
      <div v-else-if="pageCount" class="reader-pagination">
        <button @click="turnProse(false)">← 上一页</button>
        <label>{{ book.Format==='epub' ? '章节' : '页码' }}
          <input type="number" min="1" :max="pageCount" :value="position+1" @change="setPage($event.target.valueAsNumber-1); $event.target.value=position+1">
          <span>/ {{ pageCount }}</span>
        </label>
        <button @click="turnProse(true)">下一页 →</button>
      </div>
      <div v-if="csvPageCount" class="reader-pagination">
        <button :disabled="position===0" @click="changeCsvPage(position-1)">← 上一页</button>
        <span role="status">第 {{ position+1 }} / {{ csvPageCount }} 页 · {{ csvRows.length-1 }} 行</span>
        <button :disabled="position+1>=csvPageCount" @click="changeCsvPage(position+1)">下一页 →</button>
      </div>
      <button v-if="imageReady" @click="toggleImageFullscreen">切换全屏</button>
      <div class="reader-status">
        <span v-if="progress!==null && book.Format!=='pdf'">进度 {{ progress }}%</span>
        <span v-if="['mp4','webm'].includes(book.Format)">已播放 {{ durationLabel(position * 1000) }}</span>
        <span v-else-if="catalog.reading[book.ID]">已读 {{ durationLabel(catalog.reading[book.ID].DurationMS) }}</span>
        <a :href="bookURL(book,'download')" download>下载原文件</a>
      </div>
    </div>
    <p v-if="previewBusy" class="reader-message" role="status">正在读取文件…</p>
    <p v-if="previewError" class="reader-message preview-placeholder" role="alert">{{ previewError }}</p>
    <p v-else-if="videoWarning" class="reader-message" role="status">{{ videoWarning }}</p>
    <iframe v-if="book?.Format==='pdf' && !previewError" ref="pdfFrame" title="PDF 阅读器" :src="'/vendor/pdfjs/web/viewer.html?file=' + encodeURIComponent(bookURL(book,'file'))"></iframe>
    <div v-if="['mobi','azw','azw3','fb2','cbz'].includes(book?.Format) && !previewError" :key="book.ID" ref="foliateReader" class="foliate-reader" aria-label="电子书阅读器"></div>
    <div v-if="['epub','txt'].includes(book?.Format) && !configPreview && !previewError" :key="book.ID" ref="proseReader" class="prose-reader" :aria-label="book.Format.toUpperCase() + ' 阅读器'"></div>
    <article v-if="markdownPreview" class="markdown-reader" v-html="markdownPreview"></article>
    <article v-if="book?.Format === 'chm'" ref="chmReader" class="markdown-reader chm-reader"
      aria-label="CHM 阅读器" :inert="previewBusy" @click="followCHMLink">
      <div v-html="chmBody"></div>
    </article>
    <div v-if="configPreview" ref="textReader" class="text-reader config-reader" @scroll.passive="textScroll">
      <div v-if="configPreview.html" v-html="configPreview.html"></div>
      <pre v-else>{{ configPreview.text }}</pre>
    </div>
    <CsvTable v-if="csvRows" :headers="csvRows[0]" :rows="csvPageRows"></CsvTable>
    <div v-if="['mp4','webm'].includes(book?.Format) && !previewError" :key="book.ID" ref="videoSource" class="video-reader" aria-label="视频播放器"></div>
    <div v-if="imageFormats.includes(book?.Format) && !previewError" :key="book.ID" ref="imageHost" class="image-reader" aria-label="图片查看器">
      <img ref="imageSource" class="image-source" :src="bookURL(book,'file')" :alt="book.Title">
    </div>
    <p v-if="!book && catalogLoading" role="status" class="empty">正在加载书籍…</p>
    <p v-else-if="!book && catalogError" role="alert" class="empty">{{ catalogError }} <button @click="loadCatalog">重试</button></p>
    <p v-else-if="!book" class="empty">找不到可阅读的内容</p>
  </main>
</template>
