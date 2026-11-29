import { computed, ref, watch } from 'vue';

export function useSearch({ signed, catalog, query, api }, { page, parts, go }) {
  const formats = computed(() => [...new Set(catalog.value.books.map(item => item.Format))].sort());
  const searchLibrary = ref(''), searchFormat = ref(''), searchOrder = ref('title');
  const searchBooks = ref([]), searchMore = ref(false), searchBusy = ref(false), searchError = ref('');
  let searchRequest = 0;

  function search() {
    const value = query.value.trim();
    if (page.value === 'search' && (parts.value[1] || '') === value) void loadSearch();
    else go('search', value);
  }
  async function loadSearch(append = false) {
    const request = ++searchRequest;
    searchBusy.value = true;
    searchError.value = '';
    if (!append) {
      searchBooks.value = [];
      searchMore.value = false;
    }
    const params = new URLSearchParams({
      q: parts.value[1] || '', library: searchLibrary.value, format: searchFormat.value,
      sort: searchOrder.value, offset: append ? searchBooks.value.length : 0,
    });
    try {
      const result = await (await api('/api/search?' + params)).json();
      if (request !== searchRequest) return;
      searchBooks.value = append ? [...searchBooks.value, ...result.books] : result.books;
      searchMore.value = result.more;
    } catch (error) {
      if (request === searchRequest) searchError.value = error.message;
    } finally {
      if (request === searchRequest) searchBusy.value = false;
    }
  }
  watch([signed, page, () => parts.value[1], searchLibrary, searchFormat, searchOrder], () => {
    if (signed.value && page.value === 'search') void loadSearch();
    else ++searchRequest;
  });

  watch(() => catalog.value.libraries, libraries => {
    if (!libraries.some(item => item.ID === searchLibrary.value)) searchLibrary.value = '';
  });

  return { formats, searchLibrary, searchFormat, searchOrder, searchBooks, searchMore, searchBusy, searchError, search, loadSearch };
}
