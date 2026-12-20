import { send, client } from './index.js';
import { downloadFormats, videoFormats, imageFormats } from '../lib/media.js';

export const canDownload = item => item.Format && (
  !downloadFormats.includes(item.Format) ||
  client.offlineComic && ['cbr', 'cb7'].includes(item.Format) ||
  client.offlineOffice && client.serverOfflineOffice && ['doc', 'xls', 'ppt', 'rtf'].includes(item.Format) ||
  client.capabilities >= 3 && ['docx', 'pptx', 'xlsx', 'odt', 'ods', 'odp', 'cbt'].includes(item.Format)
);
export function enqueue(selection, options = {}) {
  const items = selection.filter(canDownload).map((item, order) => {
    const video = videoFormats.includes(item.Format);
    const track = !!item.Kind;
    const convert = track ? !['mp3','mp4','m4a','aac','wav','flac','ogg','opus'].includes(item.Format) : video && !['mp4','webm'].includes(item.Format);
    return { id: item.ID, kind: track ? 'track' : 'book', title: item.DisplayName || item.Title,
      format: item.Format, artist: item.Artist || item.Authors?.join('、'), album: item.Album, order,
      video, image: imageFormats.includes(item.Format), cue: !!item.Cue, ...options, convert: !!(convert || options.convert) };
  });
  if (!items.length) return window.alert('这些文件暂不支持离线阅读');
  if (!options.automatic && selection.length > 1 && !window.confirm(`下载 ${items.length} 项到离线书架？${selection.length > items.length ? '已跳过不支持的格式。' : ''}`)) return;
  send('downloads', { action: 'enqueue', items });
  return true;
}
