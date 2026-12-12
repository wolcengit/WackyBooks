import { computed, ref, watch } from 'vue';

export function useSearch({ signed, catalog, query, api, setCatalogTags, setCatalogFavorites }, { page, parts, go }) {
  const formats = computed(() => catalog.value.formats || []);
  const searchEditions = ref([]);
  const searchLibrary = ref(''), searchFormat = ref(''), searchOrder = ref('title');
  const searchBooks = ref([]), searchMore = ref(false), searchBusy = ref(false), searchError = ref('');
  let searchRequest;

  function search() {
    const value = query.value.trim();
    if (page.value === 'search' && (parts.value[1] || '') === value) void loadSearch();
    else go('search', value);
  }
  async function loadSearch(append = false) {
    searchRequest?.abort();
    const request = new AbortController();
    searchRequest = request;
    searchBusy.value = true;
    searchError.value = '';
    if (!append) {
      searchBooks.value = [];
      searchEditions.value = [];
      searchMore.value = false;
    }
    const params = new URLSearchParams({
      q: parts.value[1] || '', library: searchLibrary.value, format: searchFormat.value,
      sort: searchOrder.value, offset: append ? searchBooks.value.length : 0,
    });
    try {
      const result = await (await api('/api/search?' + params, 'GET', undefined, false, request.signal)).json();
      if (request !== searchRequest) return;
      if (append) {
        const previous = new Map(catalog.value.tags.map(tag => [tag.ID, tag.Books]));
        for (const tag of result.tags) tag.Books = [...new Set([...(previous.get(tag.ID) || []), ...tag.Books])];
        for (const [name, ids] of Object.entries(result.lists)) {
          result.lists[name] = [...new Set([...(catalog.value.lists[name] || []), ...ids])];
        }
      }
      setCatalogTags(result.tags);
      setCatalogFavorites({ lists: result.lists, favoriteDates: {} });
      searchBooks.value = append ? [...searchBooks.value, ...result.books] : result.books;
      searchEditions.value = append ? [...searchEditions.value, ...result.editions] : result.editions;
      searchMore.value = result.more;
    } catch (error) {
      if (request === searchRequest) searchError.value = error.message;
    } finally {
      if (request === searchRequest) searchBusy.value = false;
    }
  }
  watch([signed, page, () => parts.value[1], searchLibrary, searchFormat, searchOrder], () => {
    if (signed.value && page.value === 'search') void loadSearch();
    else {
      searchRequest?.abort();
      searchRequest = null;
      searchBusy.value = false;
    }
  });

  watch(() => catalog.value.libraries, libraries => {
    if (!libraries.some(item => item.ID === searchLibrary.value)) searchLibrary.value = '';
  });

  return { formats, searchLibrary, searchFormat, searchOrder, searchBooks, searchEditions, searchMore, searchBusy, searchError, search, loadSearch };
}
