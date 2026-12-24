import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { parse, lex, Session, show } from '../public/playground/query-model.js';

// query-errors.txt was made by the Go parser (query.Parse) on query-cases.json.
test('parse errors match the Go parser, position and message', () => {
  const cases = JSON.parse(fs.readFileSync(new URL('./query-cases.json', import.meta.url)));
  const want = fs.readFileSync(new URL('./query-errors.txt', import.meta.url), 'utf8').trim().split('\n');
  const got = [];
  for (const c of cases) { try { parse(c); } catch (e) { got.push(`ERR ${e.pos} ${e.message}`); } }
  assert.deepEqual(got, want);
});

test('lexer positions and strings', () => {
  const t = lex(`SET 'my key' "it's" ; GET x`);
  assert.deepEqual(t.map((x) => [x.kind, x.text, x.pos]), [['word', 'SET', 0], ['string', 'my key', 4], ['string', "it's", 13], ['semi', ';', 20], ['word', 'GET', 22], ['word', 'x', 26], ['end', '', 27]]);
  assert.equal(lex("'it''s'")[0].text, "it's");
});

test('session: parse first, then stop at the first failure', () => {
  const s = new Session();
  assert.ok(s.run('set a 1; set b').error);
  assert.equal(s.view().has('a'), false);
  const r = s.run('begin; set a 1; begin');
  assert.equal(r.results.length, 2);
  assert.match(r.error.msg, /already open/);
  assert.equal(s.run('scan from a to b').results[0].rows.join(), 'a = 1,alice = oslo');
  s.run('rollback');
  assert.equal(s.view().has('a'), false);
  assert.equal(show(parse('keys to b limit 2 from a').stmts[0]), 'Keys{From: "a", To: "b", Limit: 2}');
});
