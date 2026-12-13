import { computed, reactive, ref, watch } from 'vue';

export function useTrackCollections({ signed, api, notice }) {
  const mounted = reactive(new Map());
  const data = ref({ lists: {}, tags: [] });
  const loaded = ref(new Set());
  const revision = ref(0);
  const error = ref('');
  const ids = computed(() => signed.value ? [...mounted.keys()].sort((a, b) => a - b).join(',') : '');

  // A track can appear in the queue, player and shelf at the same time.
  function register(id) {
    mounted.set(id, (mounted.get(id) || 0) + 1);
    return () => {
      const count = mounted.get(id);
      if (count > 1) mounted.set(id, count - 1);
      else mounted.delete(id);
    };
  }

  function refresh() { revision.value++; }
  watch([ids, revision], async ([value], _, onCleanup) => {
    error.value = '';
    if (!value) {
      data.value = { lists: {}, tags: [] };
      loaded.value = new Set();
      return;
    }
    const controller = new AbortController();
    onCleanup(() => controller.abort());
    const keys = value.split(',');
    const lists = Object.create(null), tags = new Map();
    try {
      for (let i = 0; i < keys.length; i += 200) {
        const query = keys.slice(i, i + 200).join(',');
        const response = await api('/api/audio?view=collections&ids=' + query, 'GET', undefined, false, controller.signal);
        const result = await response.json();
        if (controller.signal.aborted) return;
        for (const [name, tracks] of Object.entries(result.lists)) (lists[name] ||= []).push(...tracks);
        for (const tag of result.tags) {
          if (!tags.has(tag.ID)) tags.set(tag.ID, { ID: tag.ID, Name: tag.Name, Books: [] });
          tags.get(tag.ID).Books.push(...tag.Books);
        }
      }
      data.value = { lists, tags: [...tags.values()] };
      loaded.value = new Set(keys.map(Number));
    } catch (e) {
      if (!controller.signal.aborted) error.value = notice.value = e.message;
    }
  }, { flush: 'post' });
  return { data, loaded, register, refresh, error };
}
