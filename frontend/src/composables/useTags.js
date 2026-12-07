import { computed, ref } from 'vue';

export function useTags({ catalog, api, setCatalogTags, task }, { go }, { dialog, dialogError, showDialog }) {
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
    const tags = await (await api('/api/tags', 'POST', body)).json();
    setCatalogTags(tags);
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
