<script setup>
import OfflineSelection from '../components/OfflineSelection.vue';
import { client } from '../platform/index.js';
import { enqueue } from '../platform/download.js';
import { audioFormats, videoFormats, imageFormats } from '../lib/media.js';
import { computed } from 'vue';
import { BookPlus, LibraryBig, Plus, BookOpen, ArrowRight, FolderClosed, ChevronsRight } from '@lucide/vue';
import { Button } from '@/components/ui/button';
import Landscape from '../components/Landscape.vue';
import BookCover from '../components/BookCover.vue';
import RecentShelf from '../components/RecentShelf.vue';
import ShelfGroupList from '../components/ShelfGroupList.vue';
import MediaActions from '../components/MediaActions.vue';
import AudioArt from '../components/AudioArt.vue';
import { useAppContext } from '../context.js';
import { link, dateLabel } from '../format.js';

const {
  listMode,
  session: { catalog, admin, scanPending, catalogLoading, catalogLoaded, catalogError, loadCatalog, browsePage },
  routing: { page, parts, library, go },
  libraryManager: { editLibrary },
  searchState: { formats, searchLibrary, searchFormat, searchOrder, searchMore, searchBusy, searchError, loadSearch },
  shelves: {
    workCount, title, sections, subfolders,
    groupLabel, groupRows, selectedGroup, visibleSections, turnShelfPage,
  },
  tags: { editTag, deleteTag },
  favorites: { editList, deleteList }, audio,
} = useAppContext();

const home = computed(() => page.value === 'home');
const recentBooks = computed(() => home.value ? visibleSections.value[0].books : []);
const grids = computed(() => home.value ? visibleSections.value.slice(1) : visibleSections.value);
function playTrack(track) {
  if (page.value !== 'library') return audio.playAlbumFrom(track);
  return audio.select({ library: track.Library, folder: catalog.value.browse.selected || '.' }, 0, track.ID);
}
</script>

<template>
  <main class="content bookshelf">
    <div v-if="home" class="home-banner">
      <div class="banner-scene"><Landscape banner /></div>
      <h1>我的书架</h1>
      <p v-if="catalogLoaded" class="library-summary">{{ catalog.libraries.length }} 个书库 <span aria-hidden="true">·</span> {{ workCount }} 本书</p>
      <Button v-if="catalogLoaded && recentBooks.length" as="a" :href="link('read', recentBooks[0].ID)" :title="recentBooks[0].Title" class="mt-5 rounded-lg">
        <BookOpen />继续阅读<ArrowRight />
      </Button>
    </div>
    <div v-else class="page-heading">
      <h1>{{ title }}</h1>
      <div v-if="page==='library' && library" class="library-media">
        <a v-if="library.Formats?.some(f => videoFormats.includes(f))" :href="link('video',library.ID)">视频</a>
        <a v-if="library.Formats?.some(f => audioFormats.includes(f))" :href="link('music',library.ID)">音频</a>
        <a v-if="library.Formats?.some(f => imageFormats.includes(f))" :href="link('images',library.ID)">图片</a>
      </div>
      <Button v-if="page==='tags' && catalogLoaded" @click="editTag()"><Plus />新建标签</Button>
      <Button v-if="page==='favorites'" @click="editList"><Plus />新建清单</Button>
    </div>
    <div v-if="page !== 'search' && !catalogLoaded" class="catalog-loading">
      <template v-if="catalogError">
        <p role="alert">书架加载失败 · {{ catalogError }}</p>
        <button type="button" @click="loadCatalog">重试</button>
      </template>
      <div v-else class="loading-status" role="status">
        <span class="loading-spinner" aria-hidden="true"></span>
        <span>{{ catalogLoading ? '正在加载书库、书籍和阅读记录…' : '正在连接书库…' }}</span>
      </div>
    </div>
    <section v-else-if="home && !workCount" class="empty-home">
      <LibraryBig :size="42" :stroke-width="1.35" />
      <h2>{{ scanPending ? '正在扫描书库…' : '书架还是空的' }}</h2>
      <template v-if="!scanPending">
        <p v-if="!catalog.libraries.length">{{ admin ? '添加电子书目录，扫描完成后即可阅读。' : '请联系管理员为你分配书库。' }}</p>
        <p v-else>当前书库中暂无可阅读的书籍。</p>
        <Button v-if="admin && !catalog.libraries.length" @click="editLibrary()"><Plus />添加书库</Button>
        <Button v-else-if="admin" @click="go('admin-libraries')">管理书库</Button>
      </template>
    </section>
    <template v-else>
    <div v-if="page==='search'" class="search-filters" aria-label="搜索筛选">
      <label>书库<select v-model="searchLibrary"><option value="">所有可访问书库</option><option v-for="item in catalog.libraries" :key="item.key" :value="item.ID">{{ item.Name }}</option></select></label>
      <label>格式<select v-model="searchFormat"><option value="">全部格式</option><option v-for="format in formats" :key="format" :value="format">{{ format.toUpperCase() }}</option></select></label>
      <label>排序<select v-model="searchOrder"><option value="title">书名</option><option value="favorites">收藏人数最多</option></select></label>
    </div>
    <template v-if="page==='library' && library">
      <nav class="crumbs" aria-label="目录">
        <span v-for="(name, i) in ['根目录', ...parts.slice(2)]" :key="i">
          <ChevronsRight v-if="i" :size="15" aria-hidden="true" />
          <strong v-if="i === parts.length - 2" aria-current="location">{{ name }}</strong>
          <a v-else :href="link(...parts.slice(0, i + 2))">{{ name }}</a>
        </span>
      </nav>
      <nav v-if="subfolders.length" class="subfolders" aria-label="子目录">
        <a v-for="name in subfolders" :key="name" class="button" :href="link(...parts, name)">
          <FolderClosed :size="16" aria-hidden="true" />{{ name }}
        </a>
      </nav>
    </template>
    <ShelfGroupList v-if="groupLabel && groupRows.length" :key="page"
      :browse="catalog.browse" :page-size="catalog.pageSizes?.Groups" @turn="browsePage"
      :label="groupLabel" :route="page" :groups="groupRows" :selected="selectedGroup?.id ?? selectedGroup?.name" />
    <div class="shelves">
    <p v-if="page==='search' && searchError" class="empty" role="alert">{{ searchError }}</p>
    <p v-if="page==='search' && searchBusy && !sections[0]?.books.length" class="empty" role="status">正在搜索…</p>
    <p v-if="!sections.length" class="empty">{{ page==='favorites' ? '暂无收藏清单' : page==='tags' ? '暂无标签' : '暂无书籍' }}</p>
    <RecentShelf v-if="recentBooks.length" :books="recentBooks" />
    <section v-for="section in grids" :key="section.key" class="shelf">
      <div v-if="section.name" class="section-heading">
        <h2><BookPlus v-if="home" :size="21" />{{ section.name }}</h2>
        <div v-if="page==='tags'" class="tag-actions">
          <button type="button" @click="editTag({ ID: section.id, Name: section.name })">重命名</button>
          <button type="button" class="danger" @click="deleteTag({ ID: section.id, Name: section.name })">删除标签</button>
        </div>
        <button v-if="page==='favorites'" class="danger" @click="deleteList(section.name)">删除清单</button>
      </div>
      <OfflineSelection v-if="client.capabilities >= 3" :items="[...section.books,...section.tracks]" />
      <button class="batch-save" v-if="client.capabilities && (section.books.length || section.tracks.length)" @click="enqueue([...section.books,...section.tracks])">下载本页到离线书架</button>
      <div v-if="section.books.length || section.tracks.length" class="book-grid">
        <article v-for="item in section.books" :key="item.key">
          <BookCover :item="item" />
          <div class="book-label">
            <div>
              <a class="book-title book-ellipsis" :title="item.Title" :href="link('read',item.ID)">{{ item.Title }}</a>
              <p v-if="item.Authors?.length" class="book-ellipsis" :title="item.Authors.join('、')">{{ item.Authors.join('、') }}</p>
              <p v-if="item.Publisher" class="book-ellipsis" :title="item.Publisher">{{ item.Publisher }}</p>
              <p v-if="item.Series" class="book-ellipsis" :title="item.Series">{{ item.Series }}</p>
              <p v-if="page==='search'">{{ item.FavoriteCount }} 人收藏</p>
              <p v-if="page==='favorites'">{{ catalog.favoriteDates[section.name]?.[item.ID] ? '收藏于 ' + dateLabel(catalog.favoriteDates[section.name][item.ID]) : '收藏日期未知' }}</p>
            </div>
          </div>
          <div class="book-options">
          <nav class="book-formats" :aria-label="item.Title + '的阅读格式'">
            <a v-for="edition in item.formats" :key="edition.ID" :href="link('read', edition.ID)">
              {{ edition.Format.toUpperCase() }}
            </a>
          </nav>
          <MediaActions :item="item" compact show-tags />
          </div>
        </article>
        <article v-for="t in section.tracks" :key="'track:'+t.ID" class="saved-track">
          <button type="button" :aria-label="'播放 '+t.Title" :title="t.Title" @click="playTrack(t)">
            <AudioArt :id="t.Cover && t.ID" />
            <strong class="book-ellipsis">{{ t.Title }}</strong>
            <small class="book-ellipsis">音频 · {{ t.Format.toUpperCase() }} · {{ t.Artist }}</small>
            <small class="book-ellipsis">{{ t.Album }}</small>
            <small v-if="t.Added" class="book-ellipsis">收藏于 {{ dateLabel(t.Added) }}</small>
          </button>
          <MediaActions :item="t" :compact="listMode" />
        </article>
      </div>
      <p v-else-if="!subfolders.length" class="empty">{{ section.empty || '暂无内容' }}</p>
      <nav v-if="section.pageCount > 1" class="shelf-pagination" :aria-label="(section.name || title) + '分页'">
        <button type="button" :disabled="section.currentPage === 1" @click="turnShelfPage(section, -1)">上一页</button>
        <span role="status">第 {{ section.currentPage }} / {{ section.pageCount }} 页</span>
        <button type="button" :disabled="section.currentPage === section.pageCount" @click="turnShelfPage(section, 1)">下一页</button>
      </nav>
    </section>
    <div v-if="page==='search' && searchMore" class="search-more"><button @click="loadSearch(true)" :disabled="searchBusy">加载更多</button></div>
    </div>
    </template>
  </main>
</template>

<style scoped>
.batch-save { margin-bottom: 14px; color:var(--accent-dark); font-size:.86rem; }
.bookshelf { max-width: 1680px; margin-inline: auto; padding-top: clamp(20px, 2.2vw, 36px); }
.home-banner {
  position: relative;
  isolation: isolate;
  overflow: hidden;
  margin-bottom: 28px;
  min-height: 166px;
  display: flex;
  flex-direction: column;
  justify-content: center;
  align-items: start;
  padding: 32px clamp(24px, 3vw, 50px);
  border-radius: 18px;
  background: #112d49;
  color: #fffae9;
}
.banner-scene { position: absolute; inset: 0; z-index: -1; }
.banner-scene::after { content: ''; position: absolute; inset: 0; background: linear-gradient(90deg, #0b2943f5, #0b2943aa 21%, transparent 52%), url('../assets/paper.svg'); }
.home-banner [data-slot="button"] { background: #fff8e7; color: #1e4353; }
.home-banner [data-slot="button"]:hover { background: #ffe3cf; }
.home-banner h1 { font-size: 32px; letter-spacing: .05em; }
.library-summary { margin-top: 8px; font-size: 14px; }
.library-summary span { margin-inline: 6px; }
.empty-home { display: grid; justify-items: center; text-align: center; gap: 10px; padding: clamp(48px, 10vh, 110px) 18px; color: var(--muted); }
.empty-home h2 { font-size: 21px; color: var(--ink); margin-top: 8px; }
.empty-home p { font-size: 14px; margin-bottom: 12px; }
.empty-home > svg { color: var(--accent); }
.book-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 148px), 1fr));
  gap: 30px clamp(18px, 2vw, 36px);
}
.book-grid article { min-width: 0; display: flex; flex-direction: column; }
.book-label { padding: 14px 0 4px; }
.book-label p { font-size: 13px; color: var(--muted); margin-top: 3px; }
.book-options { position: relative; margin-top: auto; }
.book-options :deep(.media-buttons) { position: absolute; right: -5px; top: 0; }
.book-options :deep(.media-buttons button) { width: 30px; height: 32px; color: var(--muted); }
.book-options :deep(.media-buttons button[aria-pressed=true]) { color: #ad7222; }
.book-options :deep(.media-buttons button.assigned) { color: var(--accent); }
.book-formats { min-height: 32px; display: flex; align-items: center; gap: 5px; margin-right: 60px; flex-wrap: wrap; }
.book-formats a { font: 600 11px/1.7 sans-serif; letter-spacing: .03em; padding: 1px 6px; background: var(--active); color: var(--accent-dark); border-radius: 5px; overflow-wrap: anywhere; }
.book-formats a:hover { text-decoration: underline; }
@media (max-width: 680px) {
  .bookshelf { padding: 16px; }
  .home-banner { min-height: 137px; padding: 23px 21px; margin-bottom: 22px; border-radius: 13px; }
  .home-banner h1 { font-size: 25px; }
  .banner-scene::after { background: linear-gradient(90deg, #0b2943ed, #0b294399 35%, transparent 61%); }
  .book-grid { grid-template-columns: repeat(auto-fill, minmax(min(43%, 125px), 1fr)); gap: 22px 18px; }
  .book-label { padding-top: 11px; }
}

.saved-track button { display: block; border: 0; padding: 0; width: 100%; text-align: left; }
.saved-track strong { margin-top: .6rem; }
.saved-track small { color: var(--muted); }
.list-mode .book-grid { display:block; }
.list-mode .book-grid article { display:grid; grid-template-columns:44px minmax(0,1fr) minmax(140px,30%); gap:16px; align-items:center; padding:10px 0; border-bottom:1px solid var(--line); }
.list-mode .book-label { padding:0; min-width:0; }
.list-mode .book-options { margin:0; }
.list-mode .book-grid .saved-track { grid-template-columns:minmax(0,1fr) auto; }
.list-mode .saved-track button { display:grid; grid-template-columns:44px minmax(0,1fr); align-items:center; column-gap:16px; }
.list-mode .saved-track .audio-art { grid-row:1/5; }
.list-mode .saved-track strong { margin:0; }
@media(max-width:600px) {
  .list-mode .book-grid article { grid-template-columns:44px minmax(0,1fr); gap:4px 10px; }
  .list-mode .book-grid .cover { grid-row:1/3; }
  .list-mode .book-options { grid-column:2; }
}
</style>
