import videojs from 'video.js';
import 'video.js/dist/video-js.css';

export function openVideo(host, source, onError) {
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
  player.src({ src: source, type: source.toLowerCase().includes('.webm') ? 'video/webm' : 'video/mp4' });
  return { destroy: () => player.dispose() };
}
