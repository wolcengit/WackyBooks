// AndroidX exposes this channel only to the selected site's main frame.
import { onUnmounted, watch, reactive } from 'vue';

const channel = window === window.top && window.WackyBooksHost;
export const client = reactive({ capabilities: 0 });
export const android = !!channel?.postMessage;
export function send(type, data = {}) {
  if (android) channel.postMessage(JSON.stringify({ type, ...data }));
}
export function listen(type, fn) {
  const listener = event => fn(event.detail);
  window.addEventListener('wb:' + type, listener);
  onUnmounted(() => window.removeEventListener('wb:' + type, listener));
}
if (android) {
  channel.onmessage = event => {
    const data = JSON.parse(event.data);
    window.dispatchEvent(new CustomEvent('wb:' + data.type, { detail: data }));
  };
}

export function installHost(session, routing, audio) {
  if (!android) return;
  watch(session.identity, info => { client.serverOfflineOffice = info?.offlineOffice === true; }, { immediate: true });
  watch(session.signed, signed => {
    if (signed && session.identity.value?.readerKey) send('identity', { reader: session.identity.value.readerKey });
    if (!signed) send('expired');
  });
  listen('logout', detail => send('signout', {keepLocal:!!detail?.keepLocal}));
  listen('redeem', async ({ verifier, code, challenge }) => {
    try {
      await session.api('/api/oidc/redeem', 'POST', { verifier, code });
      send('oidcResult', { challenge, ok: true });
      location.reload();
    } catch (e) {
      session.notice.value = e.message;
      send('oidcResult', { challenge, ok: false });
    }
  });
  listen('back', () => {
    const dialog = document.querySelector('dialog[open]');
    if (document.fullscreenElement) document.exitFullscreen();
    else if (dialog) dialog.close();
    else if (routing.account.value?.open) routing.account.value.open = false;
    else if (audio.queueOpen.value) audio.queueOpen.value = false;
    else if (!session.signed.value || routing.page.value === 'home') send('home');
    else if (routing.standalone.value) routing.back();
    else routing.go('home');
  });
  listen('background', () => {
    document.querySelectorAll('video,audio').forEach(media => media.pause());
    window.dispatchEvent(new Event('pagehide'));
  });
  listen('foreground', () => window.dispatchEvent(new Event('pageshow')));
  listen('client', data => Object.assign(client, data));
  listen('connected', () => window.dispatchEvent(new Event('online')));
  send('ready');
}
