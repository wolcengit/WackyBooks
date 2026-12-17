import { formatGroups } from '../lib/media.js';
import { ref, watch } from 'vue';

export function useLibraryManager({ api, task, notice, loadCatalog, watchScan }, { dialog, dialogMode, dialogError, showDialog }) {
  const libraryForm = ref({});
  const supportedFormats = formatGroups.flatMap(group => group.formats);
  function groupState(group) {
    const count = group.formats.filter(f => libraryForm.value.Formats.includes(f)).length;
    return count === group.formats.length ? 'all' : count ? 'partial' : 'none';
  }
  function toggleGroup(group, enabled) {
    const others = libraryForm.value.Formats.filter(f => !group.formats.includes(f));
    libraryForm.value.Formats = enabled ? [...others, ...group.formats] : others;
  }

  const directoryBrowser = ref(null), directoryBusy = ref(false), directoryError = ref('');

  function scanLibrary(lib, operation = 'scan') {
    return task(async () => {
      await api('/api/library/' + operation, 'POST', { ID: lib.ID });
      watchScan(lib.ID);
      notice.value = '书库「' + lib.Name + '」' + (operation === 'check' ? '可用性检查' : '扫描任务') + '已加入后台队列';
    });
  }

  function editLibrary(lib) {
    const formats = lib?.Kind && lib.Kind !== 'mixed' ? supportedFormats : lib?.Formats?.length ? lib.Formats : supportedFormats;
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
      const formats = libraryForm.value.Formats;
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

  return { libraryForm, supportedFormats, formatGroups, groupState, toggleGroup, directoryBrowser, directoryBusy, directoryError, scanLibrary, editLibrary, browseDirectory, selectDirectory, saveLibrary, deleteLibrary };
}
