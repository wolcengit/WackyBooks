import media from '../../../internal/server/media_formats.json';

export const imageFormats = media.images;
export const downloadFormats = [...media.office, ...media.comics.filter(f => f !== 'cbz')];
export const audioFormats = Object.keys(media.audio).sort();
export const videoFormats = Object.keys(media.video);
export const formatGroups = [
  { key: 'books', name: '图书', formats: media.books },
  { key: 'comics', name: '漫画', formats: media.comics },
  { key: 'music', name: '音频', formats: audioFormats },
  { key: 'video', name: '视频', formats: videoFormats },
  { key: 'images', name: '图片', formats: imageFormats },
  { key: 'other', name: '其他', formats: [...media.text, ...media.office] },
];
export const videoLabel = format => format === 'webm' ? 'WebM' : (media.video[format]?.extension || format).toUpperCase();

export function audioMode(track, preference, canPlay, failed = '') {
  if (preference !== 'auto') return preference;
  if (['mid', 'midi'].includes(track.Format)) return failed ? 'mp3' : 'direct';
  if (!failed && !track.Cue && canPlay(media.audio[track.Format]?.mime || '')) return 'direct';
  const lossless = /^(ape|wavpack|tta|tak|alac|flac|truehd|pcm_|dsd_)/.test(track.Codec)
    || ['ape', 'wv', 'tta', 'tak', 'flac', 'aiff', 'aif', 'wav', 'dsf', 'dff', 'thd'].includes(track.Format);
  return lossless && failed !== 'flac' && canPlay('audio/flac') ? 'flac' : 'mp3';
}
