<script setup lang="ts">
import { ref } from "vue";
import { withBase } from "vitepress";

const shots = [
  {
    id: "person",
    label: "One developer",
    alt: "The Tokenkitty overview filtered to one developer, Grace Liu: four tools rolled into one person, each with a cost and a badge saying whether it is plan fees, billed or plan usage.",
    caption: "Four tools rolled into one person: what each costs, and whether it was billed, estimated or covered by a plan.",
  },
  {
    id: "overview",
    label: "The whole team",
    alt: "The Tokenkitty overview for a 12-person team: real cost, API-equivalent cost, sessions, active people and tokens, with a stacked chart of daily cost by tool.",
    caption: "What the team spends, by tool and over time, with real cost kept apart from API-equivalent.",
  },
  {
    id: "budgets",
    label: "Budgets",
    alt: "The Tokenkitty budgets page: four monthly budgets with progress bars, threshold marks and a projection of where each one ends the month.",
    caption: "Monthly budgets by team, with a projection of where each one is heading, not only where it is.",
  },
  {
    id: "repos",
    label: "Cost per PR",
    alt: "The Tokenkitty repositories page: each repository's spend, merged pull requests and cost per merged pull request.",
    caption: "What the agents cost for each pull request that merged, repository by repository.",
  },
];
const active = ref(0);
</script>

<template>
  <section class="shots" aria-labelledby="shots-title">
    <h2 id="shots-title">See it with data</h2>
    <p class="lede">
      A demo company of 12 invented developers.
      <a href="https://tokenkitty-demo.duckdns.org" target="_blank" rel="noopener">Open the live demo</a>
      and sign in as <code>viewer@acme.example</code> with the password <code>tokenkitty-demo-2026</code>; it is read-only and starts over every night at 04:00 UTC.
      Or <a :href="withBase('/quickstart/#_2-run-the-server')">fill your own server with the same data</a> to look around before connecting anyone.
      <span class="hosting">
        Demo hosting kindly provided by
        <a href="https://bashrack.com" target="_blank" rel="noopener">Bashrack</a>.
      </span>
    </p>

    <div class="tabs" role="tablist" aria-label="Screenshots">
      <button
        v-for="(s, i) in shots"
        :key="s.id"
        role="tab"
        :aria-selected="active === i"
        :class="{ on: active === i }"
        type="button"
        @click="active = i"
      >
        {{ s.label }}
      </button>
    </div>

    <figure>
      <div class="frame">
        <img
          class="light-only"
          :src="withBase(`/screenshots/${shots[active].id}-light.webp`)"
          :alt="shots[active].alt"
          width="1280"
          height="960"
          loading="lazy"
        />
        <img
          class="dark-only"
          :src="withBase(`/screenshots/${shots[active].id}-dark.webp`)"
          :alt="shots[active].alt"
          width="1280"
          height="960"
          loading="lazy"
        />
      </div>
      <figcaption>{{ shots[active].caption }}</figcaption>
    </figure>
  </section>
</template>

<style scoped>
.shots {
  box-sizing: border-box;
  max-width: 1280px;
  margin: 0 auto;
  padding: 24px 24px 8px;
}
@media (min-width: 640px) {
  .shots {
    padding-inline: 48px;
  }
}
@media (min-width: 960px) {
  .shots {
    padding-inline: 64px;
  }
}
.shots h2 {
  margin: 0;
  font-size: 28px;
  font-weight: 650;
  letter-spacing: -0.02em;
  border: 0;
}
.lede {
  margin: 8px 0 20px;
  max-width: 640px;
  color: var(--vp-c-text-2);
  line-height: 1.6;
}
.hosting {
  display: block;
  margin-top: 6px;
  font-size: 13px;
  color: var(--vp-c-text-3);
}
.hosting a {
  color: var(--vp-c-text-2);
}
.tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 14px;
}
.tabs button {
  padding: 6px 14px;
  border: 1px solid var(--vp-c-divider);
  border-radius: 999px;
  background: var(--vp-c-bg-soft);
  color: var(--vp-c-text-2);
  font: inherit;
  font-size: 14px;
  font-weight: 500;
  cursor: pointer;
  transition:
    color 0.15s,
    border-color 0.15s;
}
.tabs button:hover {
  color: var(--vp-c-text-1);
}
.tabs button.on {
  border-color: var(--vp-c-brand-2);
  background: var(--vp-c-brand-soft);
  color: var(--vp-c-brand-1);
}
figure {
  margin: 0;
}
.frame {
  overflow: hidden;
  border: 1px solid var(--vp-c-divider);
  border-radius: 14px;
  background: var(--vp-c-bg-soft);
  box-shadow: 0 12px 40px -18px rgba(0, 0, 0, 0.35);
}
.frame img {
  display: block;
  width: 100%;
  height: auto;
}
.dark-only {
  display: none !important;
}
:global(.dark) .light-only {
  display: none !important;
}
:global(.dark) .dark-only {
  display: block !important;
}
figcaption {
  margin-top: 12px;
  max-width: 720px;
  font-size: 14px;
  line-height: 1.55;
  color: var(--vp-c-text-2);
}

@media (max-width: 639px) {
  .shots {
    padding-inline: 24px;
  }
  .shots h2 {
    font-size: 24px;
  }
}
</style>
