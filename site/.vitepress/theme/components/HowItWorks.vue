<script setup lang="ts">
const machines = ["Claude Code", "Codex", "OpenCode", "Antigravity"];
const vendors = ["Anthropic", "OpenAI", "Cursor", "GitHub Copilot", "GitHub PRs"];
</script>

<template>
  <section class="flow" aria-labelledby="flow-title">
    <h2 id="flow-title">How it works</h2>
    <p class="lede">A small collector on each machine, a server you host, and one dashboard. Nothing leaves your infrastructure.</p>

    <div class="grid">
      <div class="col">
        <div class="card">
          <p class="eyebrow">On each developer machine</p>
          <ul class="chips">
            <li v-for="m in machines" :key="m">{{ m }}</li>
          </ul>
          <p class="note">A collector reads token counts, models and timestamps from files the agents already write. Never prompts, code or paths.</p>
        </div>
        <div class="card">
          <p class="eyebrow">From vendor admin APIs</p>
          <ul class="chips">
            <li v-for="v in vendors" :key="v">{{ v }}</li>
          </ul>
          <p class="note">The server imports what the vendors bill, every hour, so the numbers match the invoice.</p>
        </div>
      </div>

      <div class="link" aria-hidden="true">
        <span>usage events, <br />no content</span>
        <svg viewBox="0 0 40 12" width="40" height="12"><path d="M0 6h36m0 0-5-5m5 5-5 5" /></svg>
      </div>

      <div class="card main">
        <p class="eyebrow">Your server</p>
        <p class="title">One program and Postgres</p>
        <ul class="points">
          <li>Dashboard built in, run with Docker</li>
          <li>Joins local and billed usage without double counting</li>
          <li>Prices tokens from vendor list prices</li>
          <li>Budgets and alerts to Slack, email or a webhook</li>
        </ul>
        <p class="foot">No telemetry. Nothing is sent to the project.</p>
      </div>

      <div class="link" aria-hidden="true">
        <span>HTTPS</span>
        <svg viewBox="0 0 40 12" width="40" height="12"><path d="M0 6h36m0 0-5-5m5 5-5 5" /></svg>
      </div>

      <div class="card main">
        <p class="eyebrow">Your team</p>
        <p class="title">One dashboard</p>
        <ul class="points">
          <li>Spend by person, team, repo, model and tool</li>
          <li>Real cost, apart from API-equivalent</li>
          <li>Cost per merged pull request</li>
          <li>Developers can see exactly what is stored about them</li>
        </ul>
        <p class="foot">Sign in with a password or your identity provider.</p>
      </div>
    </div>
  </section>
</template>

<style scoped>
.flow {
  box-sizing: border-box;
  max-width: 1280px;
  margin: 0 auto;
  padding: 64px 24px 24px;
}
@media (min-width: 640px) {
  .flow {
    padding-inline: 48px;
  }
}
@media (min-width: 960px) {
  .flow {
    padding-inline: 64px;
  }
}
.flow h2 {
  margin: 0;
  font-size: 28px;
  font-weight: 650;
  letter-spacing: -0.02em;
  border: 0;
}
.lede {
  margin: 8px 0 32px;
  max-width: 620px;
  color: var(--vp-c-text-2);
  line-height: 1.6;
}
.grid {
  display: grid;
  grid-template-columns: minmax(0, 1.25fr) auto minmax(0, 1fr) auto minmax(0, 1fr);
  align-items: stretch;
  gap: 12px;
}
.col {
  display: grid;
  gap: 12px;
}
.card {
  background: var(--vp-c-bg-soft);
  border: 1px solid var(--vp-c-divider);
  border-radius: 14px;
  padding: 18px 18px 16px;
}
.card.main {
  display: flex;
  flex-direction: column;
  background: var(--vp-c-bg-elv);
  border-color: color-mix(in srgb, var(--vp-c-brand-2) 35%, var(--vp-c-divider));
}
.eyebrow {
  margin: 0 0 10px;
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--vp-c-brand-1);
}
.title {
  margin: 0 0 10px;
  font-size: 18px;
  font-weight: 650;
  color: var(--vp-c-text-1);
}
.chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin: 0 0 12px;
  padding: 0;
  list-style: none;
}
.chips li {
  margin: 0;
  padding: 3px 10px;
  border-radius: 999px;
  border: 1px solid var(--vp-c-divider);
  background: var(--vp-c-bg);
  font-size: 13px;
  font-weight: 500;
  color: var(--vp-c-text-1);
}
.note {
  margin: 0;
  font-size: 14px;
  line-height: 1.55;
  color: var(--vp-c-text-2);
}
.foot {
  margin: auto 0 0;
  padding-top: 16px;
  font-size: 13px;
  line-height: 1.5;
  color: var(--vp-c-text-3);
}
.points {
  margin: 0;
  padding: 0;
  list-style: none;
  display: grid;
  gap: 8px;
}
.points li {
  position: relative;
  margin: 0;
  padding-left: 18px;
  font-size: 14px;
  line-height: 1.5;
  color: var(--vp-c-text-2);
}
.points li::before {
  content: "";
  position: absolute;
  left: 2px;
  top: 0.55em;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--vp-c-brand-2);
}
.link {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  color: var(--vp-c-text-3);
  font-size: 11px;
  line-height: 1.3;
  text-align: center;
}
.link svg {
  fill: none;
  stroke: var(--vp-c-brand-2);
  stroke-width: 1.75;
  stroke-linecap: round;
  stroke-linejoin: round;
}

@media (max-width: 959px) {
  .grid {
    grid-template-columns: minmax(0, 1fr);
  }
  .link {
    flex-direction: row;
    justify-content: center;
    padding: 2px 0;
  }
  .link span br {
    display: none;
  }
  .link svg {
    transform: rotate(90deg);
    margin: 14px 0;
  }
}
@media (max-width: 639px) {
  .flow {
    padding-block: 40px 8px;
  }
  .flow h2 {
    font-size: 24px;
  }
}
</style>
