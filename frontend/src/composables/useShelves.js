import { computed, ref, watch } from 'vue';
import { link } from '../format.js';

export function useShelves({ catalog, signed }, { page, parts, library, expandedFolders }, { searchBooks, searchBusy, searchError }) {
  const titleCollator = new Intl.Collator('zh-CN');
  const compareTitles = (a, b) => titleCollator.compare(a.Title, b.Title) || a.Path.localeCompare(b.Path);
  const sorted = computed(() => [...catalog.value.books].sort(compareTitles));
  const workKey = book => JSON.stringify([book.Library, book.Path.replace(/\.[^/.]+$/, '')]);
  const editionsByWork = computed(() => {
    const groups = new Map();
    for (const book of catalog.value.books) {
      const key = workKey(book);
      if (!groups.has(key)) groups.set(key, []);
      groups.get(key).push(book);
    }
    return groups;
  });
  const seriesFor = book => book.Series?.trim()
    || editionsByWork.value.get(workKey(book))?.find(edition => edition.Series?.trim())?.Series.trim();
  function groupCards(books, limit = Infinity) {
    const cards = new Map();
    for (const book of books) {
      const key = workKey(book);
      if (cards.has(key)) continue;
      const editions = [...(editionsByWork.value.get(key) || [book])]
        .sort((a, b) => a.Format.localeCompare(b.Format) || a.ID - b.ID);
      const formats = [...new Map(editions.map(edition => [edition.Format, edition])).values()];
      cards.set(key, {
        ...book, key, formats,
        Authors: book.Authors?.length ? book.Authors : editions.find(edition => edition.Authors?.length)?.Authors,
        Publisher: book.Publisher || editions.find(edition => edition.Publisher)?.Publisher,
        Series: seriesFor(book),
        coverEdition: editions.find(edition => edition.Format === 'epub')
          || editions.find(edition => edition.Format === 'pdf') || book,
      });
      if (cards.size === limit) break;
    }
    return [...cards.values()];
  }
  const workCount = computed(() => editionsByWork.value.size);
  const folderRows = computed(() => {
    if (page.value !== 'library' || !library.value) return [];
    const children = new Map();
    const populated = new Set();
    for (const book of catalog.value.books) {
      if (book.Library !== library.value.ID) continue;
      const segments = book.Path.split('/');
      segments.pop();
      for (let i = 1; i <= segments.length; i++) populated.add(segments.slice(0, i).join('/'));
    }
    for (const path of populated) {
      const segments = path.split('/');
      const name = segments.pop();
      const parent = segments.join('/');
      if (!children.has(parent)) children.set(parent, []);
      children.get(parent).push({ path, name });
    }
    const rows = [];
    function append(parent, depth) {
      const nodes = children.get(parent) || [];
      for (const node of nodes.sort((a, b) => a.name.localeCompare(b.name, 'zh-CN'))) {
        const href = link('library', library.value.ID, ...node.path.split('/'));
        const expanded = expandedFolders.value.has(href);
        rows.push({ ...node, href, depth, expanded, hasChildren: children.has(node.path) });
        if (expanded) append(node.path, depth + 1);
      }
    }
    append('', 0);
    return rows;
  });
  const currentFolder = computed(() => link(...parts.value));
  function toggleFolder(href) {
    if (expandedFolders.value.has(href)) expandedFolders.value.delete(href);
    else expandedFolders.value.add(href);
  }
  function groups(values, fallback) {
    const grouped = new Map();
    for (const item of sorted.value) {
      const names = [...new Set(values(item).map(name => name?.trim()).filter(Boolean))];
      for (const name of names.length ? names : [fallback]) {
        if (!grouped.has(name)) grouped.set(name, []);
        grouped.get(name).push(item);
      }
    }
    return [...grouped].sort(([a],[b]) => a.localeCompare(b,'zh-CN')).map(([name,books]) => ({ name, books }));
  }
  const groupLabel = computed(() => ({ publishers: '出版社列表', authors: '作者列表', series: '系列列表', tags: '标签列表' })[page.value]);
  const groupRows = computed(() => {
    if (page.value === 'publishers') return groups(b => [b.Publisher], '未知出版社');
    if (page.value === 'authors') return groups(b => b.Authors || [], '未知作者');
    if (page.value === 'tags') {
      const booksByID = new Map(catalog.value.books.map(book => [book.ID, book]));
      const rows = (catalog.value.tags || []).map(tag => ({
        id: tag.ID, name: tag.Name,
        books: tag.Books.map(id => booksByID.get(id)).filter(Boolean).sort(compareTitles),
      }));
      return rows.sort((a, b) => titleCollator.compare(a.name, b.name));
    }
    if (page.value === 'series') return groups(b => [seriesFor(b)], '未知系列');
    return [];
  });
  const selectedGroup = computed(() =>
    groupRows.value.find(group => String(group.id ?? group.name) === parts.value[1]) ?? groupRows.value[0]
  );
  const title = computed(() => ({
    home: '主页', favorites: '收藏', publishers: '出版社', authors: '作者', series: '系列', tags: '标签管理',
    library: library.value?.Name || '书库', search: '超级搜索',
  })[page.value] || '主页');
  const sections = computed(() => {
    switch (page.value) {
      case 'favorites': return Object.entries(catalog.value.lists).map(([name, ids]) => ({ name, books: sorted.value.filter(b => ids.includes(b.ID)) }));
      case 'publishers':
      case 'authors':
      case 'series':
      case 'tags': return selectedGroup.value ? [selectedGroup.value] : [];
      case 'library': {
        const directory = parts.value.slice(2).join('/');
        return [{ books: sorted.value.filter(b => b.Library === library.value?.ID && b.Path.slice(0, Math.max(0, b.Path.lastIndexOf('/'))) === directory) }];
      }
      case 'search': return [{ books: searchBooks.value, empty: '没有找到匹配的书籍' }];
      case 'home': {
        const records = catalog.value.reading;
        const books = catalog.value.books;
        const byDate = (items, date) => items
          .map(book => ({ book, timestamp: Date.parse(date(book)) }))
          .sort((a, b) => b.timestamp - a.timestamp || compareTitles(a.book, b.book))
          .map(({ book }) => book);
        const recent = byDate(books.filter(book => records[book.ID]), book => records[book.ID].Opened);
        const added = byDate(books, book => book.Added);
        return [{ name: '最近阅读', books: recent, empty: '暂无阅读记录' }, { name:'最近新增', books: added }];
      }
      default: return [];
    }
  });
  const booksPerPage = computed(() => catalog.value.booksPerPage ?? 10);
  const shelfPages = ref(new Map());
  watch(booksPerPage, () => shelfPages.value.clear());
  watch(signed, isSigned => {
    if (!isSigned) shelfPages.value.clear();
  });
  const visibleSections = computed(() => {
    if (page.value === 'search' && !searchBooks.value.length && (searchBusy.value || searchError.value)) return [];
    const paginated = ['favorites', 'publishers', 'authors', 'series', 'tags', 'library'].includes(page.value);
    const pageSize = booksPerPage.value;
    return sections.value.map(section => {
      const key = groupLabel.value ? link(page.value, section.id ?? section.name) : JSON.stringify([currentFolder.value, section.name]);
      const books = groupCards(section.books, page.value === 'home' ? 10 : Infinity);
      const pageCount = paginated ? Math.max(1, Math.ceil(books.length / pageSize)) : 1;
      const currentPage = Math.min(shelfPages.value.get(key) ?? 1, pageCount);
      const start = (currentPage - 1) * pageSize;
      return {
        ...section, key, pageCount, currentPage,
        books: paginated ? books.slice(start, start + pageSize) : books,
      };
    });
  });
  function turnShelfPage(section, step) {
    const nextPage = section.currentPage + step;
    if (nextPage >= 1 && nextPage <= section.pageCount) shelfPages.value.set(section.key, nextPage);
  }
  function coverColor(item) {
    const colors = ['#253e37','#572b43','#2e3f5e','#83552f','#44532e','#783c30'];
    return colors[item.ID % colors.length];
  }

  return { workCount, title, sections, folderRows, currentFolder, toggleFolder, groupLabel, groupRows, selectedGroup, visibleSections, turnShelfPage, coverColor };
}
