export function playbackMode(format, video, audio, canPlay) {
  const mp4 = ['mp4', 'm4v'].includes(format);
  if (!video) return mp4 || format === 'webm' ? '' : '1';
  if (format === 'webm' && (!audio || audio.ID === '0') && ['vp8', 'vp9', 'av1'].includes(video)
    && (!audio || ['opus', 'vorbis'].includes(audio.Codec))) return '';
  const copyVideo = video === 'h264' || (video === 'hevc' && canPlay('video/mp4; codecs="hvc1.1.6.L93.B0"'));
  if (!copyVideo) return '1';
  if (audio && audio.Codec !== 'aac') return 'audio';
  return mp4 && (!audio || audio.ID === '0') ? '' : 'remux';
}

export function preferredSubtitle(tracks, saved) {
  if (saved === '' || tracks.some(t => t.ID === saved)) return saved;
  const chinese = /(?:^|[. _-])(?:zh|chs|cht|chi|zho|cmn)(?:$|[. _-])|中文|简体|繁体|中英/i;
  return (tracks.find(t => chinese.test(t.Label)) || tracks.find(t => !t.Label && t.ID.startsWith('f:'))
    || tracks.find(t => t.Default) || tracks[0])?.ID ?? '';
}
