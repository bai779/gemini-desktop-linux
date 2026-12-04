// SPDX-License-Identifier: MIT
'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const test = require('node:test');

test('publish the final session list across adjacent turns and clean up on completion', t => {
  t.mock.timers.enable({apis: ['setTimeout']});
  const app = {setDesktopName() {}, on() {}, commandLine: {getSwitchValue: () => '', appendSwitch() {}}};
  const module = {exports: {}};
  vm.runInNewContext(fs.readFileSync(require.resolve('./linux.cjs'), 'utf8'), {
    module, process, setTimeout, clearTimeout, require: name => name === 'electron' ? {app} : require(name),
  });
  const {publishTurnSessions} = module.exports;
  const published = [];
  let desired = ['a'];
  const publish = () => published.push([...desired]);
  publishTurnSessions('start', publish);
  desired = [];
  publishTurnSessions('complete', publish);
  t.mock.timers.tick(1);
  desired = ['a'];
  publishTurnSessions('start', publish);
  t.mock.timers.tick(100);
  assert.deepEqual(published, [['a'], ['a']]);

  desired = [];
  publishTurnSessions('complete', publish);
  desired = ['b'];
  publishTurnSessions('start', publish);
  assert.deepEqual(published.at(-1), ['b']);
  desired = [];
  publishTurnSessions('complete', publish);
  t.mock.timers.tick(100);
  assert.deepEqual(published, [['a'], ['a'], ['b'], []]);
});
