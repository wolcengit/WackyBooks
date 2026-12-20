import assert from 'node:assert/strict';
import { test } from 'node:test';
import { exportRecord, recordKey, validRecord } from '../src/lib/readerBackup.js';

test('shelf backup keeps reader data and drops device state before export', () => {
  const key='wackybooks:shelf:reader:book-6';
  const preserved={favorite:true,tags:['Fiction'],lists:{'Reading list':true},last:2,marks:[]};
  const encoded=exportRecord(key,JSON.stringify({...preserved,completedEnd:{position:5},storageBytes:3590}),'reader');
  assert.deepEqual(JSON.parse(encoded),preserved);
  assert(validRecord(key,JSON.parse(encoded),'reader'));
  assert(!validRecord(key,{lists:{Unread:'yes'}},'reader'));
  assert(!recordKey(key+':narration-offline','reader'));
  assert(!recordKey('wackybooks:shelf:reader:cleanup','reader'));
});
test('pending audio can be restored for its original reader only', () => {
  const key='wackybooks:progress:reader:native-restored-audio';
  const value={kind:'track',id:17,data:{ReaderKey:'reader',ID:17,MutationID:'restored-audio',ContentVersion:'v1',Position:10,BaseRevision:1}};
  assert(validRecord(key,value,'reader'));
  assert.throws(()=>exportRecord(key,JSON.stringify(value),'other'));
});
