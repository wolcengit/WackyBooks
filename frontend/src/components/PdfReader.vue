<script setup>
import { ref, watch } from 'vue';
import { LoaderCircle, RefreshCw } from '@lucide/vue';
import { restorePDFDisplay } from '../lib/readingTools.js';
import { Button } from '@/components/ui/button';

const props = defineProps({ src: { type: String, required: true }, initialPage: Number });
const emit = defineEmits(['page']);
const frame = ref(null);
const attempt = ref(0);
const loading = ref('正在启动 PDF 阅读器…');
const failed = ref(false);
const slow = ref(false);

function retry() {
  failed.value = false;
  slow.value = false;
  loading.value = '正在启动 PDF 阅读器…';
  attempt.value++;
}

// A new iframe owns its own PDF.js event bus, including on retry.
watch(frame, (element, _, cleanup) => {
  if (!element) return;
  const timer = setTimeout(() => { slow.value = true; }, 12000);
  let passwordObserver;
  let bus, pdf, initialized = false;
  function pageChanged({ pageNumber }) {
    if (initialized && frame.value === element) emit('page', pageNumber - 1, pdf.pagesCount);
  }
  function restore() {
    if (frame.value !== element) return;
    restorePDFDisplay(element.contentWindow.PDFViewerApplication);
    if (props.initialPage != null) pdf.currentPageNumber = Math.min(pdf.pagesCount, props.initialPage + 1);
    // A delayed initial layout (including the local PDF.js history) can
    // emit page 1 even after documentinit. Do not turn it into a user edit.
    const intended = pdf.currentPageNumber;
    element.contentWindow.requestAnimationFrame(() => {
      if (frame.value !== element) return;
      if (pdf.currentPageNumber !== intended) pdf.currentPageNumber = intended;
      initialized = true;
    });
  }
  function fail() {
    failed.value = true;
    loading.value = '';
  }
  function rendering() { loading.value = '正在绘制页面…'; }
  function rendered({ error, cssTransform, isDetailView }) {
    if (error) return fail();
    if (!loading.value || cssTransform || isDetailView) return;
    clearTimeout(timer);
    loading.value = '';
    passwordObserver?.disconnect();
  }
  async function connect(event) {
    const viewer = event.detail?.source;
    if (viewer !== element.contentWindow) return;
    const app = viewer.PDFViewerApplication;
    try {
      await app.initializedPromise;
    } catch {
      if (frame.value === element) fail();
      return;
    }
    if (frame.value !== element) return;
    loading.value = '正在读取 PDF…';
    bus = app.eventBus;
    pdf = app.pdfViewer;
    bus.on('documentinit', restore, { once: true });
    bus.on('pagechanging', pageChanged);
    bus.on('documenterror', fail);
    bus.on('pagesinit', rendering, { once: true });
    bus.on('pagerendered', rendered);
    const dialog = app.passwordPrompt?.dialog;
    if (dialog) {
      passwordObserver = new MutationObserver(() => {
        loading.value = dialog.open ? '' : '正在读取 PDF…';
      });
      passwordObserver.observe(dialog, { attributes: true, attributeFilter: ['open'] });
    }
  }
  document.addEventListener('webviewerloaded', connect);
  cleanup(() => {
    clearTimeout(timer);
    passwordObserver?.disconnect();
    document.removeEventListener('webviewerloaded', connect);
    bus?.off('documentinit', restore);
    bus?.off('pagechanging', pageChanged);
    bus?.off('documenterror', fail);
    bus?.off('pagesinit', rendering);
    bus?.off('pagerendered', rendered);
  });
}, { flush: 'post' });
</script>

<template>
  <div class="pdf-reader-frame relative flex min-h-0 flex-1">
    <iframe v-if="!failed" :key="attempt" ref="frame" title="PDF 阅读器"
      :src="'/vendor/pdfjs/web/viewer.html?file=' + encodeURIComponent(src) + (initialPage == null ? '' : '#page=' + (initialPage + 1))"></iframe>
    <div v-if="failed" class="reader-message preview-placeholder" role="alert">
      <div>
        <p>PDF 打开失败，请检查网络或文件是否完整。</p>
        <Button variant="outline" size="sm" class="mt-3" @click="retry"><RefreshCw />重试</Button>
      </div>
    </div>
    <div v-else-if="loading" role="status" class="pdf-loading absolute inset-0 flex flex-col items-center justify-center gap-3 bg-background text-sm text-muted-foreground">
      <LoaderCircle aria-hidden="true" class="size-7 text-primary motion-safe:animate-spin" />
      {{ loading }}
      <p v-if="slow" class="px-5 text-center">如持续无法打开，请更新浏览器或 Android 系统 WebView，也可下载原文件。</p>
      <Button v-if="slow" variant="outline" size="sm" @click="retry"><RefreshCw />重新加载</Button>
    </div>
  </div>
</template>
