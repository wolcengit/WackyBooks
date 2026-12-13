import { ref, watch } from 'vue';

export function useUsers({ api, task, notice, signed, admin }, { page }, { dialog, dialogError, showDialog }) {
  const users = ref([]), userForm = ref({}), accessForm = ref({});

  const userPage = ref(1), userPages = ref(1);
  let generation = 0;
  async function loadUsers(target = userPage.value) {
    const request = ++generation;
    const result = await (await api('/api/users?page=' + target)).json();
    if (request !== generation) return;
    users.value = result.items;
    userPage.value = result.page;
    userPages.value = result.pages;
  }
  function showUsers(target) {
    void loadUsers(target).catch(error => { notice.value = error.message; });
  }
  function editUser(user) {
    userForm.value = user ? { ...user, Password: '' } : { Username: '', Password: '', Disabled: false, Source: 'local', Role: 'user' };
    showDialog('user');
  }
  function editAccess(user) {
    accessForm.value = { ID: user.ID, Username: user.Username, LibraryIDs: [...(user.LibraryIDs || [])] };
    showDialog('access');
  }
  function saveUser() {
    return task(async () => {
      const user = userForm.value;
      await api('/api/users', 'POST', user.Source === 'ldap' ? { ID: user.ID, Disabled: user.Disabled, Role: user.Role } : user);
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
      showUsers(1);
    } else {
      generation++;
      users.value = [];
      userPage.value = userPages.value = 1;
    }
  });

  return { users, userPage, userPages, showUsers, userForm, accessForm, editUser, editAccess, saveUser, saveAccess };
}
