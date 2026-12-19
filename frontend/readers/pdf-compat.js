// PDF.js runs in both the viewer and a dedicated module worker.
import 'core-js/actual/array-buffer/transfer-to-fixed-length.js';
import 'core-js/actual/array-buffer/detached.js';
import 'core-js/actual/promise/try.js';
import 'core-js/actual/object/group-by.js';
import 'core-js/actual/map/group-by.js';
import 'core-js/actual/math/sum-precise.js';
import 'core-js/actual/iterator/index.js';
import 'core-js/actual/promise/with-resolvers.js';
import 'core-js/actual/map/get-or-insert.js';
import 'core-js/actual/map/get-or-insert-computed.js';
import 'core-js/actual/weak-map/get-or-insert.js';
import 'core-js/actual/weak-map/get-or-insert-computed.js';
import 'core-js/actual/typed-array/from-base64.js';
import 'core-js/actual/typed-array/to-base64.js';
import 'core-js/actual/typed-array/to-hex.js';
import 'core-js/actual/typed-array/from-hex.js';
import 'core-js/actual/url/parse.js';
import 'core-js/actual/array-buffer/transfer.js';
import 'core-js/actual/set/difference.js';
import 'core-js/actual/set/intersection.js';
import 'core-js/actual/set/union.js';
import 'core-js/actual/regexp/escape.js';

// Older Android System WebView versions support AbortController but not any().
if (!AbortSignal.any) {
  AbortSignal.any = signals => {
    const controller = new AbortController();
    for (const source of signals) {
      if (source.aborted) {
        controller.abort(source.reason);
        break;
      }
      source.addEventListener('abort', () => controller.abort(source.reason),
        { once: true, signal: controller.signal });
    }
    return controller.signal;
  };
}
