export const dateFormat = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'short' });
export const dateLabel = value => dateFormat.format(new Date(value));
export function durationLabel(ms) {
  const seconds = Math.floor(ms / 1000);
  if (seconds < 60) return seconds + ' 秒';
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return minutes + ' 分 ' + seconds % 60 + ' 秒';
  return Math.floor(minutes / 60) + ' 小时 ' + minutes % 60 + ' 分';
}
export const link = (...segments) => '#' + segments.map(encodeURIComponent).join('/');
export const bookURL = (item, action) => '/api/book/' + item.ID + '/' + action;
