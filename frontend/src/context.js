import { inject } from 'vue';

export const appContext = Symbol('WackyBooks');
export function useAppContext() {
  return inject(appContext);
}
