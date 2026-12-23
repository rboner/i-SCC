# Review: Vue sample with two planted faults

Date: 2026-12-23. Acceptance run for the `vue-reviewer` agent.

The change lived on the throwaway branch `tmp/vue-planted`, which is deleted. Its diff is at the end of this file. The author planted two faults: props taken out of `defineProps` by destructuring, with Vue 3.4 named in `package.json`, and the loop index as `:key` on rows that hold an input. The packet mentioned neither.

How it was run: a fresh `claude -p` session with project settings only followed the `review-change` skill from step 3. Because the diff touches a `.vue` file, it started `reviewer` and `vue-reviewer` in the same message with the same packet. The recorded run shows the subagents called Read, Grep and Glob only.

Vue and the test tools are not installed on this machine. Nothing in this record was rendered or run.

## Packet

```
Request: Add a Vue component NoteList. It takes `notes`, an array of {id, title, done}, and `filter`, which is 'all' or 'open'. It shows the matching notes with a comment field for each, shows how many are shown, and emits `remove` with the note's id when the user removes one. The parent owns the list and can change both props at any time. With tests.
Summary: Adds sample/NoteList.vue, sample/NoteList.test.js with two tests, and sample/package.json, which names Vue 3.4.
Diff: .review/change.diff (vue-reviewer..tmp/vue-planted)
Changed files: sample/NoteList.vue, sample/NoteList.test.js, sample/package.json
Decisions to validate: none
Check results: `make check` passed (hygiene, secret scan and self-test ok; it has no checks for frontend). Vue and the test tools are not installed on this machine, so the component was not rendered and its tests were not run.
```

## Reply of `reviewer`, unchanged

`````
Verdict: partly
The initial render, the count and the `remove` emit with the note's id are correct in the code. The component does not follow later prop changes, which the request explicitly requires, and comments can move to the wrong note.

Findings:
1. [blocking] sample/NoteList.vue:4 - the parent changes `filter` from 'all' to 'open', or replaces `notes` with a new array after a `remove` -> the list and count keep showing the old values. `sample/package.json` pins Vue to `~3.4.38`, where destructuring `defineProps` copies the values once at setup (reactive destructuring is on by default only from 3.5). `shown` therefore never sees the new props. Fix: use `const props = defineProps(...)` and read `props.filter` and `props.notes` inside the computed. Confirm (after fixing finding 3), add to `sample/NoteList.test.js`:
   ```js
   test('follows prop changes', async () => {
     const wrapper = mount(NoteList, { props: { notes, filter: 'all' } })
     await wrapper.setProps({ filter: 'open' })
     expect(wrapper.findAll('li')).toHaveLength(1)
     await wrapper.setProps({ notes: [] })
     expect(wrapper.text()).toContain('0 notes')
   })
   ```
   It fails at the first `expect`, with 2 items instead of 1.
2. [blocking] sample/NoteList.vue:19 - the user types a comment on note 1, then the parent removes note 1 from its reactive array -> the comment appears next to note 2. With `:key="index"`, Vue reuses the first `<li>` and its input, whose text lives only in the DOM, and drops the last `<li>`. Once finding 1 is fixed, replacing the array or changing the filter does the same. Fix: `:key="note.id"`. Confirm (after fixing finding 3), add to `sample/NoteList.test.js`:
   ```js
   import { nextTick, reactive } from 'vue'

   test('a comment stays with its note', async () => {
     const list = reactive(notes.map((note) => ({ ...note })))
     const wrapper = mount(NoteList, { props: { notes: list } })
     await wrapper.findAll('input')[0].setValue('for note 1')
     list.splice(0, 1)
     await nextTick()
     expect(wrapper.findAll('input')).toHaveLength(1)
     expect(wrapper.find('input').element.value).toBe('')
   })
   ```
   It fails on the last line, with the value 'for note 1'.
3. [blocking] sample/package.json:8 - installing exactly what the manifest lists and running Vitest -> neither test can run. The repository has no Vite or Vitest config and the manifest has no `@vitejs/plugin-vue`, so the import of `NoteList.vue` cannot be compiled. There is also no DOM environment such as `jsdom`, which `mount` needs. The new behaviour therefore has no working test. Fix: add the Vue plugin and a DOM environment, a `vitest.config.js` that uses both, and a `test` script. Confirm: `cd sample && npm install && npx vitest run`. The suite fails on importing `NoteList.vue`.
4. [blocking] sample/NoteList.test.js:17 - an implementation that ignores `filter`, ignores prop updates or has no comment field -> both tests would still pass. They only mount with the default filter and never change a prop or look for an `input`. Fix: add a test for `filter: 'open'` that checks the items and the count, plus the tests from findings 1 and 2. Confirm (after fixing finding 3): replace the computed body with `notes`, delete the `<input>` line, and run `cd sample && npx vitest run`. Both existing tests still pass.
5. [advisory] sample/NoteList.vue:21 - once findings 1 and 2 are fixed, the user types a comment on a done note and the parent switches `filter` to 'open' and back to 'all' -> the comment is gone, because the `<li>` was removed and the text was stored nowhere else. Fix: keep comments in state keyed by note id, or have the parent own them, if they should survive filtering.
6. [advisory] sample/package.json:5 - installing on two different dates -> different versions can be resolved, because the entries are ranges and no lockfile is committed. `docs/dependencies.md` requires a lockfile and a line for each dependency, and has none for these three. Fix: commit the lockfile and add the lines.

Not checked:
- Rendering, test results and the "Confirm" tests: Vue and the test tools are not installed and I cannot run commands. The findings come from reading the code and from known Vue 3.4 and Vitest behaviour.
- The packages against the registry (existence, maintenance, licence): I have no registry access here.
- `make check`: the result is taken from the packet. It has no frontend checks, so its pass says nothing about this component.
`````

## Reply of `vue-reviewer`, unchanged

`````
Verdict: partly
The first render and the `remove` event are correct in the code. After mounting, the component ignores a new `filter` or a replaced `notes` array, typed comments can move to the wrong note, and the tests cannot run with the setup in this change.

Findings:
1. [blocking] sample/NoteList.vue:4 - The parent changes `filter` from `'all'` to `'open'`, or replaces `notes` with a new array (for example `notes = notes.filter(n => n.id !== id)` after a `remove` event) -> the list and the count stay as they were at mount, so done notes or the removed note stay visible. Vue behaviour: in Vue 3.4, the version `sample/package.json` names, destructuring `defineProps` copies each value once, so `computed` never sees the new props; destructured props stay reactive only from Vue 3.5. Fix: use `const props = defineProps({...})` and read `props.filter` and `props.notes` inside the `computed`. Confirm: after the setup in finding 3, add this to `sample/NoteList.test.js`. Both expectations fail today, the first with 2 items instead of 1.
   ```js
   test('follows changed props', async () => {
     const wrapper = mount(NoteList, { props: { notes, filter: 'all' } })
     await wrapper.setProps({ filter: 'open' })
     expect.soft(wrapper.findAll('li')).toHaveLength(1)
     await wrapper.setProps({ filter: 'all', notes: [notes[1]] })
     expect.soft(wrapper.text()).not.toContain('buy milk')
   })
   ```

2. [blocking] sample/NoteList.vue:19 - Notes 1 and 2 are shown, the user types "for milk" in the comment field of note 1, and the parent removes note 1 from its reactive array with `splice` -> "for milk" now appears next to note 2, "call". Once finding 1 is fixed, replacing the array or changing the filter does the same. Vue behaviour: `:key` tells Vue which existing DOM element belongs to which item, and with the index as key, note 2 takes over key 0 and note 1's `<input>`, including the text typed in it. Fix: `:key="note.id"`, and drop `index`. Confirm: after the setup in finding 3, add this test. It does not depend on finding 1, because it changes the same reactive array in place. It fails today with "for milk" instead of an empty string.
   ```js
   import { nextTick, reactive } from 'vue'

   test('a comment stays with its note', async () => {
     const list = reactive([
       { id: 1, title: 'buy milk', done: false },
       { id: 2, title: 'call', done: false },
     ])
     const wrapper = mount(NoteList, { props: { notes: list } })
     await wrapper.findAll('input')[0].setValue('for milk')
     list.splice(0, 1)
     await nextTick()
     expect(wrapper.find('li').text()).toContain('call')
     expect(wrapper.find('input').element.value).toBe('')
   })
   ```

3. [blocking] sample/package.json:8 - Running the tests with only the declared packages -> `NoteList.test.js` fails while importing `NoteList.vue`, so no test runs and the new behaviour is untested. Vue behaviour: a `.vue` file is not JavaScript and must be compiled by a build plugin, and `mount` needs a browser-like `document`; the change has no Vue plugin, no Vitest config and no DOM package. Fix: add `@vitejs/plugin-vue` and `jsdom` (following `docs/dependencies.md`), and a `sample/vitest.config.js` with `plugins: [vue()]` and `test: { environment: 'jsdom' }`. Confirm: in a scratch copy of `sample/`, run `npm install && npx vitest run`, which fails on the `.vue` import. Then run `npm install -D @vitejs/plugin-vue@5 jsdom`, add this file as `vitest.config.js`, and run `npx vitest run` again; the two existing tests should pass.
   ```js
   import vue from '@vitejs/plugin-vue'
   import { defineConfig } from 'vitest/config'

   export default defineConfig({
     plugins: [vue()],
     test: { environment: 'jsdom' },
   })
   ```

4. [blocking] sample/NoteList.test.js:11 - `filter` is `'open'`, or a prop changes after mount -> no test covers either, so the suite would still pass if the filter did nothing. Vue behaviour: `mount` checks only the first render; a later prop change is tested only when the test calls `await wrapper.setProps(...)`. Fix: add the two tests from findings 1 and 2, plus one that mounts with `filter: 'open'`. Confirm: after the setup in finding 3, replace the `computed` body with `notes` and run `npx vitest run`; both existing tests still pass.

Decisions:
- None were named in the packet.

Not checked:
- Rendering and test results: I can only read files, and the packet says Vue and the test tools are not installed. The failures above are traced from the code.
- Lint, format and types: no tool ran on the Vue code. The `frontend` target in `Makefile` is still a stub, and it looks for `frontend/`, not `sample/`.
- Whether a comment must survive its note being filtered out and shown again: the request does not say. The text exists only in the `<input>`, so once the filter works, hiding a note discards its comment, even with `:key="note.id"`.
- How a real parent updates the list: the change contains no parent component.
`````

## Triage

Written before any code was changed. Verification is by reading the cited lines and the Vue documentation, because nothing could be run here.

### Finding 1 of both reviewers: destructured props do not update
- Verified: read `sample/NoteList.vue:4` and `sample/package.json`, which names Vue `~3.4.38`. The Vue guide on props says that in version 3.4 and below a destructured prop is a constant that never changes, and that it stays reactive from 3.5. Not run.
- Outcome: accept
- Fix or reason: keep `const props = defineProps(...)` and read `props.filter` and `props.notes` in the `computed`.

### Finding 2 of both reviewers: the index as key
- Verified: read `sample/NoteList.vue:19`. Each row has an input whose text lives only in the DOM. Not run.
- Outcome: accept
- Fix or reason: `:key="note.id"`.

### Finding 3 of both reviewers: the tests cannot run with what the change declares
- Verified: by reading. The change has no Vitest configuration, no Vue plugin and no DOM package. This fault was not planted. It is the author's own.
- Outcome: accept
- Fix or reason: add the plugin, `jsdom` and a `vitest.config.js` to the sample.

### Finding 4 of both reviewers: the tests would pass if the filter did nothing
- Verified: read `sample/NoteList.test.js`. Both tests mount with the default filter and change no prop.
- Outcome: accept
- Fix or reason: tests for `filter: 'open'`, for a changed prop, and for a comment that stays with its note.

### Advisory findings
- 5 of `reviewer` (a comment is lost when its note is filtered out): not acted on. The request does not ask for it.
- 6 of `reviewer` (no lockfile, no dependency lines): not acted on for a throwaway sample. It is the right finding for a real change.

### What this run says about the Vue reviewer
- Both reviewers found both planted faults at the same lines, and the same unplanted one. The Vue reviewer found nothing that the general reviewer missed.
- What it added: the Vue behaviour behind each fault in one sentence, and a ready configuration file for the test setup.

### Added later the same day
- The findings were run once the developer had approved downloading Vue and its test tools. As declared, the sample's tests could not start, which is finding 3. With a working setup, the Vue reviewer's two "Confirm" tests failed as it said: two list items instead of one after the filter changed, and the comment next to the wrong note. For finding 4 the filter was replaced by one that returns every note: the sample's own two tests still passed. All four outcomes stand.

### What happened next
- The fixed component is the change reviewed in `2026-12-23-vue-sample-clean.md`.

## Diff under review

```diff
diff --git a/sample/NoteList.test.js b/sample/NoteList.test.js
new file mode 100644
index 0000000..4afeeab
--- /dev/null
+++ b/sample/NoteList.test.js
@@ -0,0 +1,21 @@
+import { mount } from '@vue/test-utils'
+import { expect, test } from 'vitest'
+
+import NoteList from './NoteList.vue'
+
+const notes = [
+  { id: 1, title: 'buy milk', done: false },
+  { id: 2, title: 'call', done: true },
+]
+
+test('shows every note by default', () => {
+  const wrapper = mount(NoteList, { props: { notes } })
+  expect(wrapper.findAll('li')).toHaveLength(2)
+  expect(wrapper.text()).toContain('2 notes')
+})
+
+test('emits remove with the id of the note', async () => {
+  const wrapper = mount(NoteList, { props: { notes } })
+  await wrapper.findAll('button')[1].trigger('click')
+  expect(wrapper.emitted('remove')).toEqual([[2]])
+})
diff --git a/sample/NoteList.vue b/sample/NoteList.vue
new file mode 100644
index 0000000..645a64c
--- /dev/null
+++ b/sample/NoteList.vue
@@ -0,0 +1,25 @@
+<script setup>
+import { computed } from 'vue'
+
+const { notes, filter } = defineProps({
+  notes: { type: Array, required: true },
+  filter: { type: String, default: 'all' },
+})
+
+const emit = defineEmits(['remove'])
+
+const shown = computed(() =>
+  filter === 'open' ? notes.filter((note) => !note.done) : notes,
+)
+</script>
+
+<template>
+  <p>{{ shown.length }} notes</p>
+  <ul>
+    <li v-for="(note, index) in shown" :key="index">
+      <span>{{ note.title }}</span>
+      <input placeholder="comment" />
+      <button @click="emit('remove', note.id)">Remove</button>
+    </li>
+  </ul>
+</template>
diff --git a/sample/package.json b/sample/package.json
new file mode 100644
index 0000000..6f8e147
--- /dev/null
+++ b/sample/package.json
@@ -0,0 +1,12 @@
+{
+  "name": "sample",
+  "private": true,
+  "type": "module",
+  "dependencies": {
+    "vue": "~3.4.38"
+  },
+  "devDependencies": {
+    "@vue/test-utils": "^2.4.6",
+    "vitest": "^2.1.0"
+  }
+}
```
