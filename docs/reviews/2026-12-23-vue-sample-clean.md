# Review: clean Vue sample

Date: 2026-12-23. Acceptance run for the `vue-reviewer` agent: a correct Vue change must come back with no findings from either reviewer.

The change lived on the throwaway branch `tmp/vue-clean`, which is deleted. It is the fix for the findings in `2026-12-23-vue-sample-planted.md`. Its diff is at the end of this file. It was run the same way: a fresh `claude -p` session with project settings only, the `review-change` skill from step 3, both reviewers started in the same message with the same packet. The recorded run shows the subagents called Read and Grep only.

Vue and the test tools are not installed on this machine. At the time of the review nothing in this record had been rendered or run. The triage below says what was run later.

## Packet

```
Request: Add a Vue component NoteList. It takes `notes`, an array of {id, title, done}, and `filter`, which is 'all' or 'open'. It shows the matching notes with a comment field for each, shows how many are shown, and emits `remove` with the note's id when the user removes one. The parent owns the list and can change both props at any time. A comment does not have to survive its note being filtered out. With tests. This is a throwaway sample: no lockfile and no dependency entries are wanted.
Summary: Adds sample/NoteList.vue, sample/NoteList.test.js with five tests, sample/vitest.config.js, and sample/package.json, which names Vue 3.4, the Vue plugin, jsdom and Vitest.
Diff: .review/change.diff (vue-reviewer..tmp/vue-clean)
Changed files: sample/NoteList.vue, sample/NoteList.test.js, sample/vitest.config.js, sample/package.json
Decisions to validate: none
Check results: `make check` passed (hygiene, secret scan and self-test ok; it has no checks for frontend). Vue and the test tools are not installed on this machine, so the component was not rendered and its tests were not run.
```

## Reply of `reviewer`, unchanged

`````
Verdict: does what was asked
Reading the code confirms that `sample/NoteList.vue` filters by `filter`, counts the shown notes and gives each a comment field keyed by note id. It emits `remove` with the note's id and does not mutate the props. The list is computed from the props, so it follows replaced props and in-place changes to a reactive array. Each of the five tests would fail against a component that did nothing.

Findings:
No findings.

Not checked:
- The component's rendering and the test results: Vue and the test tools are not installed, and I cannot run commands. The conclusions above come from reading the code.
- Whether the version ranges in `sample/package.json` install and work together: nothing was installed, and there is no lockfile by request.
`````

## Reply of `vue-reviewer`, unchanged

`````
Verdict: does what was asked
`sample/NoteList.vue` derives the shown notes in a `computed` that reads `props.notes` and `props.filter` directly. The list and the count therefore follow a replaced array, an in-place change to a reactive array, and a changed filter. Rows are keyed by `note.id`, so typed comments stay with their note when others are removed or reordered, and `remove` is emitted with the note's id.

Findings:
No findings.

Not checked:
- Rendering and the five tests: Vue and the test tools are not installed on this machine, and I cannot run commands. The verdict comes from reading the code. To confirm, run `npm install --no-package-lock && npm test` in `sample/` (needs the network).
- Lint, format and type checks on the Vue code: the `frontend` target in `Makefile` is still a stub, so no tool ran on `sample/`.
- Behaviour inside a real parent: the packet has no parent component. An in-place change such as `note.done = true` only updates the view if the parent holds the list in `ref` or `reactive`, because Vue does not track changes to plain objects.
`````

## Triage

No blocking findings, so there is nothing to verify or decide.

### Not checked by the reviewers
- Rendering and the five tests. Added later the same day: run in `node:22-slim`, all five passed on Vue 3.4.38.

## Diff under review

```diff
diff --git a/sample/NoteList.test.js b/sample/NoteList.test.js
new file mode 100644
index 0000000..cdbf441
--- /dev/null
+++ b/sample/NoteList.test.js
@@ -0,0 +1,53 @@
+import { mount } from '@vue/test-utils'
+import { expect, test } from 'vitest'
+import { nextTick, reactive } from 'vue'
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
+  expect(wrapper.findAll('input')).toHaveLength(2)
+})
+
+test('shows only open notes when the filter is open', () => {
+  const wrapper = mount(NoteList, { props: { notes, filter: 'open' } })
+  expect(wrapper.findAll('li')).toHaveLength(1)
+  expect(wrapper.text()).toContain('buy milk')
+  expect(wrapper.text()).not.toContain('call')
+  expect(wrapper.text()).toContain('1 notes')
+})
+
+test('follows changed props', async () => {
+  const wrapper = mount(NoteList, { props: { notes, filter: 'all' } })
+  await wrapper.setProps({ filter: 'open' })
+  expect(wrapper.findAll('li')).toHaveLength(1)
+  await wrapper.setProps({ filter: 'all', notes: [notes[1]] })
+  expect(wrapper.text()).not.toContain('buy milk')
+  expect(wrapper.text()).toContain('1 notes')
+})
+
+test('emits remove with the id of the note', async () => {
+  const wrapper = mount(NoteList, { props: { notes } })
+  await wrapper.findAll('button')[1].trigger('click')
+  expect(wrapper.emitted('remove')).toEqual([[2]])
+})
+
+test('a comment stays with its note', async () => {
+  const list = reactive([
+    { id: 1, title: 'buy milk', done: false },
+    { id: 2, title: 'call', done: false },
+  ])
+  const wrapper = mount(NoteList, { props: { notes: list } })
+  await wrapper.findAll('input')[0].setValue('for milk')
+  list.splice(0, 1)
+  await nextTick()
+  expect(wrapper.find('li').text()).toContain('call')
+  expect(wrapper.find('input').element.value).toBe('')
+})
diff --git a/sample/NoteList.vue b/sample/NoteList.vue
new file mode 100644
index 0000000..10e03ac
--- /dev/null
+++ b/sample/NoteList.vue
@@ -0,0 +1,25 @@
+<script setup>
+import { computed } from 'vue'
+
+const props = defineProps({
+  notes: { type: Array, required: true },
+  filter: { type: String, default: 'all' },
+})
+
+const emit = defineEmits(['remove'])
+
+const shown = computed(() =>
+  props.filter === 'open' ? props.notes.filter((note) => !note.done) : props.notes,
+)
+</script>
+
+<template>
+  <p>{{ shown.length }} notes</p>
+  <ul>
+    <li v-for="note in shown" :key="note.id">
+      <span>{{ note.title }}</span>
+      <input placeholder="comment" />
+      <button @click="emit('remove', note.id)">Remove</button>
+    </li>
+  </ul>
+</template>
diff --git a/sample/package.json b/sample/package.json
new file mode 100644
index 0000000..21c7485
--- /dev/null
+++ b/sample/package.json
@@ -0,0 +1,17 @@
+{
+  "name": "sample",
+  "private": true,
+  "type": "module",
+  "scripts": {
+    "test": "vitest run"
+  },
+  "dependencies": {
+    "vue": "~3.4.38"
+  },
+  "devDependencies": {
+    "@vitejs/plugin-vue": "^5.1.4",
+    "@vue/test-utils": "^2.4.6",
+    "jsdom": "^25.0.1",
+    "vitest": "^2.1.0"
+  }
+}
diff --git a/sample/vitest.config.js b/sample/vitest.config.js
new file mode 100644
index 0000000..ef61d9c
--- /dev/null
+++ b/sample/vitest.config.js
@@ -0,0 +1,7 @@
+import vue from '@vitejs/plugin-vue'
+import { defineConfig } from 'vitest/config'
+
+export default defineConfig({
+  plugins: [vue()],
+  test: { environment: 'jsdom' },
+})
```
