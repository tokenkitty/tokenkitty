<script setup lang="ts">
import { withBase } from "vitepress";

const sent = [
  "Token counts and request counts",
  "The model and which provider serves it",
  "Timestamps and opaque session IDs",
  "The repository name, from the git remote",
  "Your email, and the machine's OS and a hashed name",
];
const never = [
  "Prompts and model responses",
  "File contents, diffs and code",
  "File paths and directory names",
  "Shell commands and tool output",
  "API keys, secrets and environment variables",
];
</script>

<template>
  <section class="trust" aria-labelledby="trust-title">
    <h2 id="trust-title">Built to be trusted on a developer's machine</h2>
    <p class="lede">
      Teams only install a collector they trust. So what it sends is small, written down, and enforced by tests rather than by promises.
    </p>
    <div class="cols">
      <div class="card">
        <p class="eyebrow">Sent</p>
        <ul class="list yes">
          <li v-for="s in sent" :key="s">{{ s }}</li>
        </ul>
      </div>
      <div class="card never">
        <p class="eyebrow">Never read, never sent</p>
        <ul class="list no">
          <li v-for="n in never" :key="n">{{ n }}</li>
        </ul>
      </div>
    </div>
    <p class="more">
      Every reader has a test that plants marker text in each content field and fails if any of it appears in the output.
      <a :href="withBase('/what-we-collect')">See a real payload, field by field</a>.
    </p>
  </section>
</template>

<style scoped>
/* Inside the home page's markdown area, which already has the side padding. */
.trust {
  padding: 56px 0 8px;
}
.trust h2 {
  margin: 0;
  font-size: 28px;
  font-weight: 650;
  letter-spacing: -0.02em;
  border: 0;
}
.lede {
  margin: 8px 0 28px;
  max-width: 640px;
  color: var(--vp-c-text-2);
  line-height: 1.6;
}
.cols {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}
.card {
  background: var(--vp-c-bg-soft);
  border: 1px solid var(--vp-c-divider);
  border-radius: 14px;
  padding: 18px 20px;
}
.eyebrow {
  margin: 0 0 12px;
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--vp-c-brand-1);
}
.never .eyebrow {
  color: var(--vp-c-text-1);
}
.list {
  margin: 0;
  padding: 0;
  list-style: none;
  display: grid;
  gap: 9px;
}
.list li {
  position: relative;
  margin: 0;
  padding-left: 26px;
  font-size: 15px;
  line-height: 1.45;
  color: var(--vp-c-text-1);
}
.list li::before {
  position: absolute;
  left: 0;
  top: 0;
  width: 18px;
  height: 18px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  font-size: 11px;
  font-weight: 700;
  line-height: 1;
}
.yes li::before {
  content: "✓";
  background: var(--vp-c-brand-soft);
  color: var(--vp-c-brand-1);
}
.no li::before {
  content: "✕";
  background: var(--vp-c-default-soft);
  color: var(--vp-c-text-2);
}
.more {
  margin: 20px 0 0;
  max-width: 720px;
  font-size: 14px;
  line-height: 1.6;
  color: var(--vp-c-text-2);
}

@media (max-width: 719px) {
  .cols {
    grid-template-columns: minmax(0, 1fr);
  }
}
@media (max-width: 639px) {
  .trust {
    padding-block: 40px 8px;
  }
  .trust h2 {
    font-size: 24px;
  }
}
</style>
