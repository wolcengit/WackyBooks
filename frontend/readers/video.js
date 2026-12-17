import videojs from 'video.js';
import 'video.js/dist/video-js.css';

export function openVideo(host, source, onError, { format, resume, compatible, originalDuration, onPosition, onPlay, onNoVideo, onSubtitleError, autoplay }) {
  const element = document.createElement('video');
  element.className = 'video-js vjs-big-play-centered';
  element.setAttribute('playsinline', '');
  host.append(element);
  const player = videojs(element, {
    controls: true, responsive: true, fluid: true,
    preload: compatible ? 'none' : 'metadata',
    html5: { nativeTextTracks: true },
    controlBar: { subsCapsButton: false, remainingTimeDisplay: !compatible, progressControl: !compatible || !originalDuration },
  });
  player.on('error', () => onError(player.error()?.code));
  player.one('playing', () => {
    if (!element.videoWidth || !element.videoHeight) onNoVideo();
  });
  const offset = compatible ? resume : 0;
  player.one('loadedmetadata', () => {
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
  player.src({ src: source, type: compatible || format === 'm4v' ? 'video/mp4' : 'video/' + format });
  if (autoplay) player.play()?.catch(() => {});

  // Load only the selected track. Keep the original cue times for delay changes.
  let track, cues = [], delay = 0;
  function setDelay(seconds) {
    delay = seconds;
    for (const { cue, start, end } of cues) {
      cue.startTime = start + delay - offset;
      cue.endTime = end + delay - offset;
    }
  }
  function setSubtitle(url, seconds) {
    track?.remove();
    track = null;
    cues = [];
    delay = seconds;
    if (!url) return;
    const next = document.createElement('track');
    track = next;
    next.kind = 'subtitles';
    next.src = url;
    next.onload = () => {
      if (next !== track) return;
      cues = Array.from(next.track.cues || [], cue => ({ cue, start: cue.startTime, end: cue.endTime }));
      setDelay(delay);
      next.track.mode = 'showing';
    };
    next.onerror = () => { if (next === track) onSubtitleError(); };
    element.append(next);
    next.track.mode = 'hidden';
  }
  return {
    setSubtitle, setDelay, playing: () => !player.paused(),
    destroy() { track = null; player.dispose(); },
  };
}
