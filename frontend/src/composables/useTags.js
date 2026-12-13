import { computed, ref } from 'vue';

export function useTags({ catalog, api, setCatalogTags, task, loadCatalog }, { go, page }, { dialog, dialogError, showDialog }, tracks) {
  const book = ref(null), editionID = ref(null), editingTag = ref(null), tagName = ref('');
  const selectedTags = computed(() => book.value?.Kind ? tracks.data.value.tags : catalog.value.tags);
  function indexTags(tags) {
    const byBook = new Map();
    for (const tag of tags) {
      for (const id of tag.Books) {
        if (!byBook.has(id)) byBook.set(id, []);
        byBook.get(id).push(tag);
      }
    }
    return byBook;
  }
  const tagsByBook = computed(() => indexTags(catalog.value.tags || []));
  const tagsByTrack = computed(() => indexTags(tracks.data.value.tags));

  function bookTags(item) {
    if (item.Kind) return tagsByTrack.value.get(item.ID) || [];
    return [...new Set((item.formats || [item]).flatMap(edition => tagsByBook.value.get(edition.ID) || []))];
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
    function update(current, id) {
      const tags = current.filter(tag => tag.ID !== change.ID);
      if (change.Action !== 'delete') {
        const previous = current.find(tag => tag.ID === change.ID);
        const ids = new Set(previous?.Books);
        if (id && (change.Assigned || change.Action === 'create')) ids.add(id);
        else if (change.Action === 'assign') ids.delete(id);
        tags.push({ ID: change.ID, Name: change.Name || previous?.Name, Books: [...ids] });
      }
      return tags.sort((a, b) => a.Name.localeCompare(b.Name, 'zh-CN'));
    }
    if (!change.Track || change.Action === 'create') setCatalogTags(update(catalog.value.tags, change.Book));
    if (!change.Book || change.Action === 'create') {
      tracks.data.value.tags = update(tracks.data.value.tags, change.Track);
      tracks.refresh();
    }
    if (page.value === 'tags') await loadCatalog();
  }

  function target() {
    return book.value.Kind ? { track: editionID.value } : { book: editionID.value };
  }

  function saveTag(forBook = false) {
    return task(async () => {
      await changeTag(forBook
        ? { action: 'create', name: tagName.value, ...target() }
        : { action: editingTag.value ? 'rename' : 'create', id: editingTag.value?.ID, name: tagName.value });
      tagName.value = '';
      if (!forBook) dialog.value.close();
    }, dialogError);
  }

  function assignTag(tag, assigned) {
    return task(() => changeTag({ action: 'assign', id: tag.ID, ...target(), assigned }), dialogError);
  }

  function deleteTag(tag) {
    if (confirm('删除标签「' + tag.Name + '」并解除所有关联？')) {
      return task(async () => {
        await changeTag({ action: 'delete', id: tag.ID });
        go('tags');
      });
    }
  }

  return { book, selectedTags, editionID, editingTag, tagName, bookTags, editBookTags, editTag, saveTag, assignTag, deleteTag };
}
