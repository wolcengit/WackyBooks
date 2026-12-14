import { computed } from 'vue';
import { link } from '../format.js';

const seriesFormats = new Set(['epub', 'pdf', 'txt', 'mobi', 'azw', 'azw3', 'fb2', 'cbz', 'chm']);

export function useShelves({ catalog, browsePage }, { page, parts, library, expandedFolders }, { searchBooks, searchEditions, searchBusy, searchError }) {
  const titleCollator = new Intl.Collator('zh-CN');
  const compareTitles = (a, b) => titleCollator.compare(a.DisplayName || a.Title, b.DisplayName || b.Title) || a.Path.localeCompare(b.Path);
  const booksByID = computed(() => new Map(catalog.value.books.map(book => [book.ID, book])));
  const pageBooks = info => (info?.ids || []).map(id => booksByID.value.get(id)).filter(Boolean);
  const workKey = book => JSON.stringify([book.Library, book.Path.replace(/\.[^/.]+$/, '')]);
  const editionsByWork = computed(() => {
    const groups = new Map();
    for (const book of page.value === 'search' ? searchEditions.value : catalog.value.books) {
      const key = workKey(book);
      if (!groups.has(key)) groups.set(key, []);
      groups.get(key).push(book);
    }
    return groups;
  });
  function seriesFor(book) {
    if (!seriesFormats.has(book.Format)) return;
    return book.Series?.trim() || editionsByWork.value.get(workKey(book))
      ?.find(edition => seriesFormats.has(edition.Format) && edition.Series?.trim())?.Series.trim();
  }
  function groupCards(books, limit = Infinity) {
    const cards = new Map();
    for (const book of books) {
      const key = workKey(book);
      if (cards.has(key)) continue;
      const editions = [...(editionsByWork.value.get(key) || [book])]
        .sort((a, b) => a.Format.localeCompare(b.Format) || a.ID - b.ID);
      const formats = [...new Map(editions.map(edition => [edition.Format, edition])).values()];
      cards.set(key, {
        ...book, key, formats, Title: book.DisplayName || book.Title,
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
  const workCount = computed(() => catalog.value.workCount ?? editionsByWork.value.size);
  const folderRows = computed(() => {
    if (page.value !== 'library' || !library.value) return [];
    const children = new Map();
    for (const path of catalog.value.directories[library.value.ID] || []) {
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
  const groupLabel = computed(() => ({ publishers: '出版社列表', authors: '作者列表', series: '系列列表', tags: '标签列表' })[page.value]);
  const groupRows = computed(() => {
    if (catalog.value.browse) return catalog.value.browse.names.map(name => ({ name }));
    if (page.value === 'tags') {
      const rows = (catalog.value.tags || []).map(tag => ({
        id: tag.ID, name: tag.Name,
        books: tag.ID === catalog.value.tagID ? pageBooks(catalog.value.tagPage) : [],
      }));
      return rows.sort((a, b) => titleCollator.compare(a.name, b.name));
    }
    return [];
  });
  const selectedGroup = computed(() => {
    const browse = catalog.value.browse;
    if (browse) return browse.selected ? { name: browse.selected, books: catalog.value.books } : null;
    return groupRows.value.find(group => group.id === catalog.value.tagID) ?? groupRows.value[0];
  });
  const title = computed(() => ({
    home: '主页', favorites: '收藏', publishers: '出版社', authors: '作者', series: '系列', tags: '标签管理',
    library: library.value?.Name || '书库', search: '超级搜索',
  })[page.value] || '主页');
  const sections = computed(() => {
    switch (page.value) {
      case 'favorites': return Object.keys(catalog.value.lists).map(name => ({ name, books: pageBooks(catalog.value.favoritePages?.[name]) }));
      case 'publishers':
      case 'authors':
      case 'series':
      case 'tags': return selectedGroup.value ? [selectedGroup.value] : [];
      case 'library': return [{ books: catalog.value.books }];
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
  const visibleSections = computed(() => {
    if (page.value === 'search' && !searchBooks.value.length && (searchBusy.value || searchError.value)) return [];
    return sections.value.map(section => {
      const key = groupLabel.value ? link(page.value, section.id ?? section.name) : JSON.stringify([currentFolder.value, section.name]);
      const books = groupCards(section.books, page.value === 'home' ? 10 : Infinity);
      const info = catalog.value.browse ?? catalog.value.tagPage ?? catalog.value.favoritePages?.[section.name];
      return { ...section, key, books, tracks: info?.tracks || [], pageCount: info?.pages ?? 1, currentPage: info?.page ?? 1 };
    });
  });
  function turnShelfPage(section, step) {
    const nextPage = section.currentPage + step;
    if (nextPage < 1 || nextPage > section.pageCount) return;
    browsePage(nextPage, catalog.value.browse?.groupPage, page.value === 'favorites' ? section.name : undefined);
  }
  function coverColor(item) {
    const colors = ['#335b52','#974a38','#344c61','#966c3b','#4d5140','#754257','#416473','#744236'];
    return colors[item.ID % colors.length];
  }

  return { workCount, title, sections, folderRows, currentFolder, toggleFolder, groupLabel, groupRows, selectedGroup, visibleSections, turnShelfPage, coverColor };
}
