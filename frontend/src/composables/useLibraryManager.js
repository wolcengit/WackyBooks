import { ref, watch } from 'vue';

export function useLibraryManager({ api, task, notice, loadCatalog }, { dialog, dialogMode, dialogError, showDialog }) {
  const libraryForm = ref({});
  const supportedFormats = ['pdf','epub','txt','mobi','azw','azw3','fb2','cbz','md','csv','json','jsonl','yaml','toml','ini','properties','java','c','h','cc','cpp','cxx','hpp','hh','hxx','cs','go','py','pyi','js','mjs','cjs','jsx','ts','mts','cts','tsx','rs','sh','bash','zsh','sql','html','htm','css','png','jpg','jpeg','gif','bmp','webp','mp4','webm'];
  const formatGroups = [
    { key: 'ebook', name: '电子书', formats: ['pdf','epub','txt','mobi','azw','azw3','fb2'] },
    { key: 'comic', name: '漫画', formats: ['cbz'] },
    { key: 'code', name: '配置和源码', formats: ['json','jsonl','yaml','toml','ini','properties','java','c','h','cc','cpp','cxx','hpp','hh','hxx','cs','go','py','pyi','js','mjs','cjs','jsx','ts','mts','cts','tsx','rs','sh','bash','zsh','sql','html','htm','css'] },
    { key: 'image', name: '图片', formats: ['png','jpg','jpeg','gif','bmp','webp'] },
    { key: 'video', name: '视频', formats: ['mp4','webm'] },
    { key: 'other', name: '其他', formats: ['csv', 'md'] },
  ];

  const selectedFormatGroups = ref([]);

  const directoryBrowser = ref(null), directoryBusy = ref(false), directoryError = ref('');

  function scan() {
    return task(async () => {
      await api('/api/scan', 'POST');
      await loadCatalog();
      notice.value = '扫描任务已加入后台队列';
    });
  }
  function scanLibrary(lib) {
    return task(async () => {
      await api('/api/library/scan', 'POST', { ID: lib.ID });
      await loadCatalog();
      notice.value = '书库「' + lib.Name + '」扫描任务已加入后台队列';
    });
  }

  function editLibrary(lib) {
    const formats = lib?.Formats?.length ? lib.Formats : supportedFormats;
    selectedFormatGroups.value = formatGroups.filter(group => group.formats.every(format => formats.includes(format))).map(group => group.key);
    libraryForm.value = lib ? { ...lib, Formats: [...formats] } : { Name: '', Directory: '', Formats: [...supportedFormats] };
    directoryBrowser.value = null;
    directoryError.value = '';
    showDialog('library');
  }
  async function browseDirectory(path = libraryForm.value.Directory) {
    if (directoryBusy.value) return;
    directoryBusy.value = true;
    directoryError.value = '';
    try {
      const params = new URLSearchParams();
      if (path?.trim()) params.set('path', path.trim());
      const query = params.toString();
      directoryBrowser.value = await (await api('/api/directories' + (query ? '?' + query : ''))).json();
    } catch (error) {
      directoryError.value = error.message;
    } finally {
      directoryBusy.value = false;
    }
  }
  function selectDirectory(path) {
    libraryForm.value.Directory = path;
    directoryBrowser.value = null;
    directoryError.value = '';
  }
  function saveLibrary() {
    return task(async () => {
      const formats = formatGroups.filter(group => selectedFormatGroups.value.includes(group.key)).flatMap(group => group.formats);
      await api('/api/library', 'POST', { ...libraryForm.value, Formats: formats });
      await loadCatalog();
      dialog.value.close();
    }, dialogError);
  }
  function deleteLibrary(lib) {
    if (!confirm('删除书库「' + lib.Name + '」？目录中的文件会保留。')) return;
    return task(async () => {
      await api('/api/library', 'DELETE', { id: lib.ID });
      await loadCatalog();
    });
  }

  watch(dialogMode, mode => {
    if (!mode) {
      directoryBrowser.value = null;
      directoryError.value = '';
    }
  });

  return { libraryForm, supportedFormats, formatGroups, selectedFormatGroups, directoryBrowser, directoryBusy, directoryError, scan, scanLibrary, editLibrary, browseDirectory, selectDirectory, saveLibrary, deleteLibrary };
}
