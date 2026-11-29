import { ref, watch } from 'vue';

export function useUsers({ api, task, notice, signed, admin }, { page }, { dialog, dialogError, showDialog }) {
  const users = ref([]), userForm = ref({}), accessForm = ref({});

  async function loadUsers() {
    users.value = await (await api('/api/users')).json();
  }
  function editUser(user) {
    userForm.value = user ? { ...user, Password: '' } : { Username: '', Password: '', Disabled: false, Source: 'local' };
    showDialog('user');
  }
  function editAccess(user) {
    accessForm.value = { ID: user.ID, Username: user.Username, LibraryIDs: [...(user.LibraryIDs || [])] };
    showDialog('access');
  }
  function saveUser() {
    return task(async () => {
      await api('/api/users', 'POST', userForm.value);
      await loadUsers();
      dialog.value.close();
      notice.value = '用户已保存';
    }, dialogError);
  }
  function saveAccess() {
    return task(async () => {
      await api('/api/users/access', 'POST', accessForm.value);
      await loadUsers();
      dialog.value.close();
      notice.value = '书库授权已保存';
    }, dialogError);
  }

  watch([page, admin, signed], ([route, isAdmin, isSigned]) => {
    if (route === 'admin-users' && isAdmin && isSigned) {
      void loadUsers().catch(error => { notice.value = error.message; });
    }
  });

  return { users, userForm, accessForm, editUser, editAccess, saveUser, saveAccess };
}
