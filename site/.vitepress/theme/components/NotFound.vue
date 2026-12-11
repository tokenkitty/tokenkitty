<script setup lang="ts">
import { withBase } from "vitepress";

const links = [
  { text: "Quickstart", href: "/quickstart/" },
  { text: "What we collect", href: "/what-we-collect" },
  { text: "How cost is counted", href: "/cost" },
  { text: "FAQ", href: "/faq" },
];
</script>

<template>
  <div class="nf">
    <img :src="withBase('/favicon.svg')" alt="" width="64" height="64" />
    <h1>That page has walked the plank</h1>
    <p>It may have moved, or the link may be wrong. These are good places to start:</p>
    <ul>
      <li v-for="l in links" :key="l.href">
        <a :href="withBase(l.href)">{{ l.text }}</a>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.nf {
  max-width: 560px;
  margin: 0 auto;
  padding: 96px 24px 120px;
  text-align: center;
}
.nf img {
  margin: 0 auto 20px;
}
.nf h1 {
  margin: 0 0 12px;
  font-size: 28px;
  font-weight: 650;
  letter-spacing: -0.02em;
}
.nf p {
  margin: 0 0 20px;
  color: var(--vp-c-text-2);
  line-height: 1.6;
}
.nf ul {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.nf a {
  display: inline-block;
  padding: 6px 14px;
  border: 1px solid var(--vp-c-divider);
  border-radius: 999px;
  background: var(--vp-c-bg-soft);
  font-size: 14px;
  font-weight: 500;
  color: var(--vp-c-text-1);
  text-decoration: none;
}
.nf a:hover {
  border-color: var(--vp-c-brand-2);
  color: var(--vp-c-brand-1);
}
</style>
