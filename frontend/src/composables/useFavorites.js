import { ref, watch } from 'vue';

export function useFavorites({ catalog, api, setCatalogFavorites, task }, { page }, { loadSearch }, { dialog, dialogMode, dialogError, showDialog }) {
  const listName = ref(''), selectedBook = ref(null);

  function editList() { listName.value = ''; showDialog('list'); }
  async function listAction(action, name, item) {
    const favorites = await (await api('/api/list', 'POST', { action, name, book: item?.ID })).json();
    setCatalogFavorites(favorites);
    if (page.value === 'search' && action !== 'create') void loadSearch();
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
  function chooseLists(item) { selectedBook.value = item; showDialog('favorites'); }
  function toggleList(name) {
    return task(() => listAction('toggle', name, selectedBook.value), dialogError);
  }
  function isFavorite(item) { return Object.values(catalog.value.lists).some(ids => ids.includes(item.ID)); }

  watch(dialogMode, mode => { if (!mode) selectedBook.value = null; });

  return { listName, selectedBook, editList, createList, deleteList, chooseLists, toggleList, isFavorite };
}
