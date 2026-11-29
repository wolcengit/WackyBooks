import { nextTick, ref, watch } from 'vue';

export function useDialogs({ signed }) {
  const dialog = ref(null), dialogMode = ref(''), dialogError = ref('');

  function setDialogElement(element) {
    dialog.value = element;
  }

  function showDialog(mode) {
    dialogMode.value = mode;
    dialogError.value = '';
    void nextTick(() => {
      if (dialog.value && !dialog.value.open) dialog.value.showModal();
    });
  }

  function closeDialog() {
    dialogMode.value = '';
    dialogError.value = '';
  }
  watch(signed, loggedIn => { if (!loggedIn) dialog.value?.close(); });

  return { dialog, dialogMode, dialogError, setDialogElement, showDialog, closeDialog };
}
