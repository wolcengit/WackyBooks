<script setup>
import ShelfGroupList from '../components/ShelfGroupList.vue';
import MediaActions from '../components/MediaActions.vue';
import AudioArt from '../components/AudioArt.vue';
import { useAppContext } from '../context.js';
import { link, bookURL, dateLabel, durationLabel } from '../format.js';

const {
  session: { catalog, admin, imageVersion, catalogLoading, catalogLoaded, catalogError, loadCatalog, browsePage },
  routing: { page, parts, library, go },
  searchState: { formats, searchLibrary, searchFormat, searchOrder, searchMore, searchBusy, searchError, loadSearch },
  shelves: {
    workCount, title, sections, folderRows, currentFolder, toggleFolder,
    groupLabel, groupRows, selectedGroup, visibleSections, turnShelfPage, coverColor,
  },
  tags: { editTag, deleteTag },
  favorites: { editList, deleteList }, audio,
} = useAppContext();
</script>

<template>
  <main class="content">
    <div class="page-heading" :class="{ 'home-banner': page==='home' }">
      <div>
        <h1>{{ page==='home' ? '我的书架' : title }}</h1>
        <p v-if="page==='home' && catalogLoaded" class="library-summary">{{ catalog.libraries.length }} 个书库 <span aria-hidden="true">·</span> {{ workCount }} 本书</p>
      </div>
        <div v-if="page==='home'" class="book-stack" aria-hidden="true"><i></i><i></i><i></i></div>
      <button v-if="page==='tags' && catalogLoaded" class="primary" @click="editTag()">＋ 新建标签</button>
      <button v-if="page==='favorites'" class="primary" @click="editList">＋ 新建清单</button>
      <button v-if="admin && page==='home' && catalogLoaded && !catalog.libraries.length" class="primary" @click="go('admin-libraries')">＋ 添加书库</button>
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
    <template v-else>
    <div v-if="page==='search'" class="search-filters" aria-label="搜索筛选">
      <label>书库<select v-model="searchLibrary"><option value="">所有可访问书库</option><option v-for="item in catalog.libraries" :key="item.key" :value="item.ID">{{ item.Name }}</option></select></label>
      <label>格式<select v-model="searchFormat"><option value="">全部格式</option><option v-for="format in formats" :key="format" :value="format">{{ format.toUpperCase() }}</option></select></label>
      <label>排序<select v-model="searchOrder"><option value="title">书名</option><option value="favorites">收藏人数最多</option></select></label>
    </div>
    <template v-if="page==='library' && library">
      <nav class="crumbs" aria-label="目录">
        <a v-if="library.Formats?.some(f => ['mp4','webm'].includes(f))" :href="link('video',library.ID)">视频</a>
        <template v-if="library.Formats?.includes('mp3')"><a :href="link('music',library.ID)">音乐</a><a :href="link('audiobook',library.ID)">有声书</a></template>
        <a :href="link('library',library.ID)">根目录</a>
        <template v-for="(segment,i) in parts.slice(2)" :key="i"><span>/</span><a :href="link(...parts.slice(0,i+3))">{{ segment }}</a></template>
      </nav>
    </template>
    <ShelfGroupList v-if="groupLabel && groupRows.length" :key="page"
      :browse="catalog.browse" @turn="browsePage"
      :label="groupLabel" :route="page" :groups="groupRows" :selected="selectedGroup?.id ?? selectedGroup?.name" />
    <div :class="{ 'library-layout': page==='library' && library }">
    <nav v-if="page==='library' && library" class="directory-tree" aria-label="目录树">
      <ul>
        <li class="directory-row">
          <a :href="link('library',library.ID)" :aria-current="parts.length===2 ? 'location' : null">根目录</a>
        </li>
        <li v-for="node in folderRows" :key="node.href" class="directory-row" :style="{ '--depth': node.depth }">
          <button v-if="node.hasChildren" type="button" :aria-expanded="node.expanded" :aria-label="(node.expanded ? '折叠 ' : '展开 ')+node.name" @click="toggleFolder(node.href)">{{ node.expanded ? '▾' : '▸' }}</button>
          <span v-else class="directory-spacer" aria-hidden="true"></span>
          <a :href="node.href" :aria-current="currentFolder===node.href ? 'location' : null">{{ node.name }}</a>
        </li>
      </ul>
    </nav>
    <div class="shelves">
    <p v-if="page==='search' && searchError" class="empty" role="alert">{{ searchError }}</p>
    <p v-if="page==='search' && searchBusy && !sections[0]?.books.length" class="empty" role="status">正在搜索…</p>
    <p v-if="!sections.length" class="empty">{{ page==='favorites' ? '暂无收藏清单' : page==='tags' ? '暂无标签' : '暂无书籍' }}</p>
    <section v-for="section in visibleSections" :key="section.key" class="shelf">
      <div v-if="section.name" class="section-heading">
        <h2>{{ section.name }}</h2>
        <div v-if="page==='tags'" class="tag-actions">
          <button type="button" @click="editTag({ ID: section.id, Name: section.name })">重命名</button>
          <button type="button" class="danger" @click="deleteTag({ ID: section.id, Name: section.name })">删除标签</button>
        </div>
        <button v-if="page==='favorites'" class="danger" @click="deleteList(section.name)">删除清单</button>
      </div>
      <p v-if="!section.books.length && !section.tracks.length" class="empty">{{ section.empty || '暂无内容' }}</p>
      <div v-else class="book-grid">
        <article v-for="item in section.books" :key="item.key">
          <a :href="link('read',item.ID)" :aria-label="'阅读 '+item.Title" class="cover" :style="{ '--cover': coverColor(item) }">
            <span class="book-ellipsis">{{ item.Title }}</span>
            <img :key="imageVersion" :src="bookURL(item.coverEdition,'cover')+'?v='+imageVersion" alt="" loading="lazy" @error="$event.target.hidden=true">
          </a>
          <div class="book-label">
            <div>
              <a class="book-title book-ellipsis" :title="item.Title" :href="link('read',item.ID)">{{ item.Title }}</a>
              <p v-if="item.Authors?.length" class="book-ellipsis" :title="item.Authors.join('、')">{{ item.Authors.join('、') }}</p>
              <p v-if="item.Publisher" class="book-ellipsis" :title="item.Publisher">{{ item.Publisher }}</p>
              <p v-if="item.Series" class="book-ellipsis" :title="item.Series">{{ item.Series }}</p>
              <p v-if="page==='search'">{{ item.FavoriteCount }} 人收藏</p>
              <p v-if="page==='favorites'">{{ catalog.favoriteDates[section.name]?.[item.ID] ? '收藏于 ' + dateLabel(catalog.favoriteDates[section.name][item.ID]) : '收藏日期未知' }}</p>
              <template v-if="section.name==='最近阅读' && catalog.reading[item.ID]">
                <p>上次阅读 {{ dateLabel(catalog.reading[item.ID].Opened) }}</p>
                <p><span v-if="catalog.reading[item.ID].Progress!==null">{{ catalog.reading[item.ID].Progress }}% · </span>{{ durationLabel(catalog.reading[item.ID].DurationMS) }}</p>
              </template>
            </div>
          </div>
          <nav class="book-formats" :aria-label="item.Title + '的阅读格式'">
            <a v-for="edition in item.formats" :key="edition.ID" :href="link('read', edition.ID)">
              {{ edition.Format.toUpperCase() }}
            </a>
          </nav>
          <MediaActions :item="item" />
        </article>
        <article v-for="t in section.tracks" :key="'track:'+t.ID" class="saved-track">
          <button type="button" :aria-label="'播放 '+t.Title" :title="t.Title" @click="audio.playWork(t)">
            <AudioArt :id="t.Cover && t.ID" />
            <strong class="book-ellipsis">{{ t.Title }}</strong>
            <small class="book-ellipsis">{{ t.Kind==='music' ? '音乐' : '有声书' }} · {{ t.Format.toUpperCase() }} · {{ t.Artist }}</small>
            <small class="book-ellipsis">{{ t.Album }}</small>
            <small v-if="t.Added" class="book-ellipsis">收藏于 {{ dateLabel(t.Added) }}</small>
          </button>
          <MediaActions :item="t" />
        </article>
      </div>
      <nav v-if="section.pageCount > 1" class="shelf-pagination" :aria-label="(section.name || title) + '分页'">
        <button type="button" :disabled="section.currentPage === 1" @click="turnShelfPage(section, -1)">上一页</button>
        <span role="status">第 {{ section.currentPage }} / {{ section.pageCount }} 页</span>
        <button type="button" :disabled="section.currentPage === section.pageCount" @click="turnShelfPage(section, 1)">下一页</button>
      </nav>
    </section>
    <div v-if="page==='search' && searchMore" class="search-more"><button @click="loadSearch(true)" :disabled="searchBusy">加载更多</button></div>
    </div>
    </div>
    </template>
  </main>
</template>

<style scoped>
.saved-track button { display: block; border: 0; padding: 0; width: 100%; text-align: left; }
.saved-track strong { margin-top: .6rem; }
.saved-track small { color: var(--muted); }
</style>
