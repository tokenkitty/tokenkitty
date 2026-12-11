<template>
  <p class="credit">
    Demo and docs hosting kindly provided by
    <a href="https://bashrack.com" target="_blank" rel="noopener">Bashrack</a>.
  </p>
</template>

<style scoped>
/* The footer is hidden on pages with a sidebar, so the credit sits at the bottom of the sidebar. */
.credit {
  margin: 24px 0 0;
  padding-top: 16px;
  border-top: 1px solid var(--vp-c-divider);
  font-size: 12px;
  line-height: 1.5;
  color: var(--vp-c-text-3);
}
.credit a {
  color: var(--vp-c-text-2);
  text-decoration: underline;
  text-underline-offset: 2px;
}
.credit a:hover {
  color: var(--vp-c-brand-1);
}
</style>
