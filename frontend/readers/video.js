import videojs from 'video.js';
import 'video.js/dist/video-js.css';

export function openVideo(host, source, onError, { format, resume, onPosition, onPlay }) {
  const element = document.createElement('video');
  element.className = 'video-js vjs-big-play-centered';
  element.setAttribute('playsinline', '');
  host.append(element);
  const player = videojs(element, {
    controls: true,
    responsive: true,
    fluid: true,
    preload: 'metadata',
  });
  player.on('error', onError);
  player.one('loadedmetadata', () => {
    if (resume > 0 && resume < player.duration()) player.currentTime(resume);
    const update = event => {
      const duration = player.duration(), seconds = player.currentTime();
      if (!Number.isFinite(duration) || duration <= 0 || !Number.isFinite(seconds)) return;
      const percent = player.ended() ? 100 : Math.min(99, Math.floor(seconds / duration * 100));
      onPosition(Math.floor(seconds), percent, event.type !== 'timeupdate');
    };
    player.on(['timeupdate', 'seeked', 'pause', 'ended'], update);
  });
  player.on('play', onPlay);
  player.src({ src: source, type: 'video/' + format });
  return { destroy: () => player.dispose() };
}
