import { ref, watch } from 'vue';

export function useLibraryManager({ api, task, notice, loadCatalog, watchScan }, { dialog, dialogMode, dialogError, showDialog }) {
  const libraryForm = ref({});
  const supportedFormats = ['pdf','epub','txt','mobi','azw','azw3','fb2','cbz','md','csv','json','jsonl','yaml','toml','ini','properties','java','c','h','cc','cpp','cxx','hpp','hh','hxx','cs','go','py','pyi','js','mjs','cjs','jsx','ts','mts','cts','tsx','rs','sh','bash','zsh','sql','html','htm','css','png','jpg','jpeg','gif','bmp','webp','mp4','webm'];
  const formatGroups = [
    { key: 'ebook', name: '电子书', formats: ['pdf','epub','txt','mobi','azw','azw3','fb2'] },
    { key: 'comic', name: '漫画', formats: ['cbz'] },
    { key: 'code', name: '配置和源码', formats: ['json','jsonl','yaml','toml','ini','properties','java','c','h','cc','cpp','cxx','hpp','hh','hxx','cs','go','py','pyi','js','mjs','cjs','jsx','ts','mts','cts','tsx','rs','sh','bash','zsh','sql','html','htm','css'] },
    { key: 'image', name: '图片', formats: ['png','jpg','jpeg','gif','bmp','webp'] },
    { key: 'video', name: '视频', formats: ['mp4','webm'] },
    { key: 'audio', name: '音频', formats: ['aac','flac','m4a','m4b','mp3','ogg','opus','wav'] },
    { key: 'other', name: '其他', formats: ['csv', 'md'] },
  ];

  const selectedFormatGroups = ref([]);

  const directoryBrowser = ref(null), directoryBusy = ref(false), directoryError = ref('');

  function scan() {
    return task(async () => {
      await api('/api/scan', 'POST');
      watchScan();
      notice.value = '扫描任务已加入后台队列';
    });
  }
  function scanLibrary(lib) {
    return task(async () => {
      await api('/api/library/scan', 'POST', { ID: lib.ID });
      watchScan();
      notice.value = '书库「' + lib.Name + '」扫描任务已加入后台队列';
    });
  }

  function editLibrary(lib) {
    const formats = lib?.Formats?.length ? lib.Formats : supportedFormats;
    selectedFormatGroups.value = formatGroups.filter(group => group.formats.every(format => formats.includes(format))).map(group => group.key);
    libraryForm.value = lib ? { ...lib, Kind: lib.Kind || 'mixed', Formats: [...formats] } : { Name: '', Directory: '', Kind: 'mixed', Formats: [...supportedFormats] };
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
      const formats = formatGroups.flatMap(group => {
        if (selectedFormatGroups.value.includes(group.key)) return group.formats;
        const subset = group.formats.filter(f => libraryForm.value.Formats.includes(f));
        return subset.length < group.formats.length ? subset : [];
      });
      if (!formats.length && libraryForm.value.Kind === 'mixed') throw new Error('请至少选择一种格式');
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
