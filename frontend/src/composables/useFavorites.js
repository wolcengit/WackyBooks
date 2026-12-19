import { canDownload, enqueue } from '../platform/download.js';
import { computed, ref, watch } from 'vue';

export function useFavorites({ catalog, api, setCatalogFavorites, task, loadCatalog }, { page }, { loadSearch }, { dialog, dialogMode, dialogError, showDialog }, tracks, subscriptions) {
  const listName = ref(''), selectedBook = ref(null);
  const favoriteID = ref(null);
  const selectedLists = computed(() => selectedBook.value?.Kind ? tracks.data.value.lists : catalog.value.lists);

  function editList() { listName.value = ''; showDialog('list'); }
  async function listAction(action, name, item) {
    const target = item?.Kind ? { track: item.ID } : { book: item && favoriteID.value };
    const result = await (await api('/api/list?delta=1', 'POST', { action, name, ...target })).json();
    name = result.name;
    if(result.added && action==='toggle' && subscriptions.autoFavorite.value && item){
      const file=item.Kind?item:item.formats?.find(f=>f.ID===target.book)||item;
      if(canDownload(file))enqueue([{...item,...file}],{automatic:true});
    }
    function update(previous, id) {
      const lists = Object.assign(Object.create(null), previous);
      if (action === 'delete') delete lists[name];
      else if (action === 'create') lists[name] = [];
      else {
        const ids = new Set(lists[name]);
        if (result.added) ids.add(id);
        else ids.delete(id);
        lists[name] = [...ids];
      }
      return lists;
    }
    if (!target.track) setCatalogFavorites({ lists: update(catalog.value.lists, target.book), favoriteDates: catalog.value.favoriteDates });
    if (!target.book) {
      tracks.data.value.lists = update(tracks.data.value.lists, target.track);
      tracks.refresh();
    }
    if (page.value === 'favorites') await loadCatalog();
    if (page.value === 'search' && target.book) void loadSearch();
  }
  function createList() {
    return task(async () => {
      await listAction('create', listName.value);
      if (selectedBook.value) showDialog('favorites');
      else dialog.value.close();
    }, dialogError);
  }
  function deleteList(name) {
    if (confirm('删除收藏清单「' + name + '」？')) return task(() => listAction('delete', name));
  }
  function chooseLists(item) {
    selectedBook.value = item;
    favoriteID.value = isFavoriteID(item.ID, selectedLists.value) ? item.ID
      : item.formats?.find(f => isFavoriteID(f.ID, selectedLists.value))?.ID ?? item.ID;
    showDialog('favorites');
  }
  function toggleList(name) {
    return task(() => listAction('toggle', name, selectedBook.value), dialogError);
  }
  function isFavoriteID(id, lists) { return Object.values(lists).some(ids => ids.includes(id)); }
  function isFavorite(item) {
    const lists = item.Kind ? tracks.data.value.lists : catalog.value.lists;
    return (item.formats || [item]).some(f => isFavoriteID(f.ID, lists));
  }

  watch(dialogMode, mode => { if (!mode) selectedBook.value = null; });

  return { listName, selectedBook, selectedLists, favoriteID, editList, createList, deleteList, chooseLists, toggleList, isFavorite };
}
