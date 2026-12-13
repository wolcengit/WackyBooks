import videojs from 'video.js';
import 'video.js/dist/video-js.css';

export function openVideo(host, source, onError, { format, resume, compatible, originalDuration, onPosition, onPlay, onNoVideo }) {
  const element = document.createElement('video');
  element.className = 'video-js vjs-big-play-centered';
  element.setAttribute('playsinline', '');
  host.append(element);
  const player = videojs(element, {
    controls: true,
    responsive: true,
    fluid: true,
    preload: compatible ? 'none' : 'metadata',
  });
  player.on('error', () => onError(player.error()?.code));
  player.one('playing', () => {
    if (!element.videoWidth || !element.videoHeight) onNoVideo();
  });
  player.one('loadedmetadata', () => {
    const offset = compatible ? resume : 0;
    if (!compatible && resume > 0 && resume < player.duration()) player.currentTime(resume);
    const update = event => {
      // A fragmented stream's reported duration can just be the buffered prefix.
      const duration = compatible ? originalDuration : player.duration();
      const seconds = player.currentTime() + offset;
      if (!Number.isFinite(seconds)) return;
      const percent = player.ended() ? 100 : Number.isFinite(duration) && duration > 0
        ? Math.min(99, Math.floor(seconds / duration * 100)) : null;
      onPosition(Math.floor(seconds), percent, event.type !== 'timeupdate');
    };
    player.on(['timeupdate', 'seeked', 'pause', 'ended'], update);
  });
  player.on('play', onPlay);
  player.src({ src: source, type: 'video/' + format });
  return { destroy: () => player.dispose() };
}
