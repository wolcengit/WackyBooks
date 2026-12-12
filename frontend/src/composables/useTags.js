import { computed, ref } from 'vue';

export function useTags({ catalog, api, setCatalogTags, task, loadCatalog }, { go, page }, { dialog, dialogError, showDialog }) {
  const book = ref(null), editionID = ref(null), editingTag = ref(null), tagName = ref('');
  const tagsByBook = computed(() => {
    const byBook = new Map();
    for (const tag of catalog.value.tags || []) {
      for (const id of tag.Books) {
        if (!byBook.has(id)) byBook.set(id, []);
        byBook.get(id).push(tag);
      }
    }
    return byBook;
  });

  function bookTags(item) {
    return [...new Set(item.formats.flatMap(edition => tagsByBook.value.get(edition.ID) || []))];
  }

  function editBookTags(item) {
    book.value = item;
    editionID.value = item.ID;
    tagName.value = '';
    showDialog('book-tags');
  }

  function editTag(tag = null) {
    editingTag.value = tag;
    tagName.value = tag?.Name || '';
    showDialog('tag');
  }

  async function changeTag(body) {
    const change = await (await api('/api/tags?delta=1', 'POST', body)).json();
    const tags = catalog.value.tags.filter(tag => tag.ID !== change.ID);
    if (change.Action !== 'delete') {
      const previous = catalog.value.tags.find(tag => tag.ID === change.ID);
      const ids = new Set(previous?.Books);
      if (change.Book && (change.Assigned || change.Action === 'create')) ids.add(change.Book);
      else if (change.Action === 'assign') ids.delete(change.Book);
      tags.push({ ID: change.ID, Name: change.Name || previous?.Name, Books: [...ids] });
    }
    setCatalogTags(tags.sort((a, b) => a.Name.localeCompare(b.Name, 'zh-CN')));
    if (page.value === 'tags') await loadCatalog();
  }

  function saveTag(forBook = false) {
    return task(async () => {
      await changeTag(forBook
        ? { action: 'create', name: tagName.value, book: editionID.value }
        : { action: editingTag.value ? 'rename' : 'create', id: editingTag.value?.ID, name: tagName.value });
      tagName.value = '';
      if (!forBook) dialog.value.close();
    }, dialogError);
  }

  function assignTag(tag, assigned) {
    return task(() => changeTag({ action: 'assign', id: tag.ID, book: editionID.value, assigned }), dialogError);
  }

  function deleteTag(tag) {
    if (confirm('删除标签「' + tag.name + '」并解除它与所有书籍的关联？')) {
      return task(async () => {
        await changeTag({ action: 'delete', id: tag.id });
        go('tags');
      });
    }
  }

  return { book, editionID, editingTag, tagName, bookTags, editBookTags, editTag, saveTag, assignTag, deleteTag };
}
