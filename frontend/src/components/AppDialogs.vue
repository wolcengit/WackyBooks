<script setup>
import { watchEffect } from 'vue';
import { useAppContext } from '../context.js';

const {
  tracks,
  session: { catalog, busy },
  dialogs: { dialog, dialogMode, dialogError, setDialogElement, closeDialog },
  userManager: { userForm, accessForm, saveUser, saveAccess },
  libraryManager: { libraryForm, formatGroups, groupState, toggleGroup, directoryBrowser, directoryBusy, directoryError, browseDirectory, selectDirectory, saveLibrary },
  tags: { book, selectedTags, editionID, editingTag, tagName, saveTag, assignTag },
  favorites: { selectedBook, selectedLists, favoriteID, listName, createList, editList, toggleList },
} = useAppContext();

watchEffect(cleanup => {
  const item = dialogMode.value === 'book-tags' ? book.value : selectedBook.value;
  if (dialogMode.value && item?.Kind) cleanup(tracks.register(item.ID));
});
</script>

<template>
  <dialog :ref="setDialogElement" @close="closeDialog">
    <form v-if="dialogMode==='user'" class="form" @submit.prevent="saveUser">
      <h2>{{ userForm.ID ? '编辑用户' : '新增本地用户' }}</h2>
      <p v-if="userForm.Source==='ldap'">LDAP 用户名：<strong>{{ userForm.Username }}</strong></p>
      <label v-else>用户名<input v-model="userForm.Username" :readonly="!!userForm.ID" required maxlength="128" autocomplete="off"></label>
      <p v-if="!userForm.ID" class="admin-hint">本地账户使用不含 <code>@</code> 的用户名登录。</p>
      <label v-if="userForm.Source==='local'">{{ userForm.ID ? '重置密码' : '初始密码' }}
        <input v-model="userForm.Password" type="password" :required="!userForm.ID" minlength="8" maxlength="72" autocomplete="new-password" :placeholder="userForm.ID ? '留空保留当前密码' : ''">
      </label>
      <label>角色<select v-model="userForm.Role">
        <option value="user">普通用户</option>
        <option value="admin">管理员</option>
      </select></label>
      <label class="checkbox"><input v-model="userForm.Disabled" type="checkbox">停用账户</label>
      <p v-if="dialogError" class="error" role="alert">{{ dialogError }}</p>
      <div class="actions"><button type="button" @click="dialog.close()">取消</button><button class="primary" :disabled="busy">保存用户</button></div>
    </form>
    <form v-if="dialogMode==='access'" class="form" @submit.prevent="saveAccess">
      <h2>书库授权 · {{ accessForm.Username }}</h2>
      <p v-if="!catalog.libraries.length" class="admin-hint">请先添加书库。</p>
      <fieldset v-else class="library-options">
        <legend>允许访问的书库</legend>
        <label v-for="library in catalog.libraries" :key="library.ID" class="checkbox"><input v-model="accessForm.LibraryIDs" type="checkbox" :value="library.ID">{{ library.Name }}</label>
      </fieldset>
      <p v-if="dialogError" class="error" role="alert">{{ dialogError }}</p>
      <div class="actions"><button type="button" @click="dialog.close()">取消</button><button class="primary" :disabled="busy">保存授权</button></div>
    </form>
    <form v-if="dialogMode==='library'" class="form" @submit.prevent="saveLibrary">
      <h2>{{ libraryForm.ID ? '编辑书库' : '新增书库' }}</h2>
      <label>书库名称<input v-model="libraryForm.Name" required maxlength="100"></label>
      <label>绝对目录
        <span class="directory-input"><input v-model="libraryForm.Directory" placeholder="/books/library1" required><button type="button" :disabled="directoryBusy" @click="browseDirectory()">浏览</button></span>
      </label>
      <label>书库类型<select v-model="libraryForm.Kind">
        <option value="mixed">综合库</option>
        <option v-for="group in formatGroups.filter(g => g.key !== 'other')" :key="group.key" :value="group.key">{{ group.name }}库</option>
      </select></label>
      <fieldset v-if="libraryForm.Kind==='mixed'" class="library-options format-options">
        <legend>支持的文件格式</legend>
        <label v-for="group in formatGroups" :key="group.name" class="format-group checkbox" :title="group.formats.join('、')">
          <input type="checkbox" :checked="groupState(group)==='all'" :indeterminate="groupState(group)==='partial'" @change="toggleGroup(group, $event.target.checked)">{{ group.name }}
        </label>
      </fieldset>
      <section v-if="directoryBrowser || directoryBusy || directoryError" class="directory-picker" aria-label="选择服务器目录">
        <div v-if="directoryBrowser" class="directory-picker-toolbar">
          <strong :title="directoryBrowser.Path">{{ directoryBrowser.Path }}</strong>
          <div class="actions">
            <button type="button" :disabled="directoryBusy || !directoryBrowser.Parent" @click="browseDirectory(directoryBrowser.Parent)">上级</button>
            <button type="button" class="primary" :disabled="directoryBusy" @click="selectDirectory(directoryBrowser.Path)">选择此目录</button>
          </div>
        </div>
        <p v-if="directoryBusy" class="directory-picker-status" role="status">正在读取目录…</p>
        <p v-if="directoryError" class="error directory-picker-status" role="alert">{{ directoryError }}</p>
        <div v-if="directoryBrowser?.Directories.length" class="directory-options" role="list" aria-label="子目录">
          <button v-for="directory in directoryBrowser.Directories" :key="directory.Path" type="button" :disabled="directoryBusy" @click="browseDirectory(directory.Path)">
            <span aria-hidden="true">▰</span><span>{{ directory.Name }}</span>
          </button>
        </div>
        <p v-else-if="directoryBrowser && !directoryBusy" class="directory-picker-status">此目录下没有子目录</p>
      </section>
      <p v-if="dialogError" class="error" role="alert">{{ dialogError }}</p>
      <div class="actions"><button type="button" @click="dialog.close()">取消</button><button class="primary" :disabled="busy">保存</button></div>
    </form>
    <form v-if="dialogMode==='tag'" class="form" @submit.prevent="saveTag()">
      <h2>{{ editingTag ? '重命名标签' : '新建标签' }}</h2>
      <label>标签名称<input v-model.trim="tagName" required maxlength="60"></label>
      <p v-if="dialogError" class="error" role="alert">{{ dialogError }}</p>
      <div class="actions"><button type="button" @click="dialog.close()">取消</button><button class="primary" :disabled="busy">保存</button></div>
    </form>
    <form v-if="dialogMode==='book-tags'" class="form" @submit.prevent="saveTag(true)">
      <h2>标签 · {{ book.DisplayName || book.Title }}</h2>
      <label v-if="book.formats?.length > 1">书籍格式
        <select v-model="editionID" :disabled="busy">
          <option v-for="edition in book.formats" :key="edition.ID" :value="edition.ID">{{ edition.Format.toUpperCase() }}</option>
        </select>
      </label>
      <fieldset v-if="selectedTags.length" class="library-options tag-options" :disabled="busy">
        <legend>已有标签</legend>
        <label v-for="tag in selectedTags" :key="tag.ID" class="checkbox">
          <input type="checkbox" :checked="tag.Books.includes(editionID)" @click.prevent="assignTag(tag, !tag.Books.includes(editionID))">
          {{ tag.Name }}
        </label>
      </fieldset>
      <label>新标签名称<input v-model.trim="tagName" required maxlength="60"></label>
      <p v-if="dialogError" class="error" role="alert">{{ dialogError }}</p>
      <div class="actions">
        <button type="button" @click="dialog.close()">完成</button>
        <button class="primary" :disabled="busy || !tagName">新建并添加</button>
      </div>
    </form>
    <form v-if="dialogMode==='list'" class="form" @submit.prevent="createList">
      <h2>新建收藏清单</h2>
      <label>清单名称<input v-model="listName" required maxlength="60"></label>
      <p v-if="dialogError" class="error" role="alert">{{ dialogError }}</p>
      <div class="actions"><button type="button" @click="dialog.close()">取消</button><button class="primary" :disabled="busy">创建</button></div>
    </form>
    <div v-if="dialogMode==='favorites' && selectedBook" class="form">
      <h2>收藏清单</h2>
      <label v-if="selectedBook.formats?.length > 1">书籍格式
        <select v-model="favoriteID" :disabled="busy">
          <option v-for="edition in selectedBook.formats" :key="edition.ID" :value="edition.ID">{{ edition.Format.toUpperCase() }}</option>
        </select>
      </label>
      <label v-for="(ids,name) in selectedLists" :key="name" class="checkbox"><input type="checkbox" :checked="ids.includes(favoriteID)" :disabled="busy" @click.prevent="toggleList(name)">{{ name }}</label>
      <p v-if="dialogError" class="error" role="alert">{{ dialogError }}</p>
      <div class="actions"><button @click="editList">新建清单</button><button class="primary" @click="dialog.close()">完成</button></div>
    </div>
  </dialog>
</template>
