<script setup>
import { useAppContext } from '../context.js';

const {
  session: { ldapEnabled },
  userManager: { users, userPage, userPages, showUsers, editUser, editAccess },
} = useAppContext();
</script>

<template>
  <main class="content">
    <div class="page-heading">
      <h1>用户管理</h1>
      <button class="primary" @click="editUser()">＋ 新增本地用户</button>
    </div>
    <div class="table-wrap">
      <table class="responsive-list">
        <thead><tr><th>用户</th><th>来源</th><th>角色</th><th>状态</th><th>书库授权</th><th>操作</th></tr></thead>
        <tbody>
          <tr v-if="userPage === 1"><td>Admin</td><td>本地</td><td>管理员</td><td>启用</td><td>全部书库</td><td></td></tr>
          <tr v-for="user in users" :key="user.ID">
            <td>{{ user.Username }}</td><td>{{ user.Source==='ldap' ? 'LDAP' : user.Source==='oidc' ? 'OIDC' : '本地' }}</td>
            <td>{{ user.Role === 'admin' ? '管理员' : user.Role === 'user' ? '普通用户' : '跟随登录源' }}</td>
            <td>{{ user.Disabled ? '停用' : '启用' }}</td>
            <td>{{ user.Role === 'admin' ? '全部书库' : user.LibraryIDs?.length ? user.LibraryIDs.length + ' 个书库' : '未授权' }}</td>
            <td><div class="actions">
              <button @click="editUser(user)">编辑</button>
              <button v-if="user.Role !== 'admin'" @click="editAccess(user)">书库授权</button>
            </div></td>
          </tr>
        </tbody>
      </table>
    </div>
    <nav v-if="userPages > 1" class="shelf-pagination">
      <button :disabled="userPage === 1" @click="showUsers(userPage - 1)">上一页</button>
      {{ userPage }} / {{ userPages }}
      <button :disabled="userPage === userPages" @click="showUsers(userPage + 1)">下一页</button>
    </nav>
    <p v-if="ldapEnabled" class="admin-hint">LDAP 用户首次登录后会出现在此列表。</p>
  </main>
</template>
