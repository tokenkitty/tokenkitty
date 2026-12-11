import DefaultTheme from "vitepress/theme";
import type { Theme } from "vitepress";
import { h } from "vue";
import HowItWorks from "./components/HowItWorks.vue";
import ProductShots from "./components/ProductShots.vue";
import HomeTrust from "./components/HomeTrust.vue";
import HostingCredit from "./components/HostingCredit.vue";
import NotFound from "./components/NotFound.vue";
import "./custom.css";

export default {
  extends: DefaultTheme,
  Layout: () =>
    h(DefaultTheme.Layout, null, {
      "home-hero-after": () => [h(ProductShots), h(HowItWorks)],
      "not-found": () => h(NotFound),
      "sidebar-nav-after": () => h(HostingCredit),
    }),
  enhanceApp({ app }) {
    app.component("HomeTrust", HomeTrust);
  },
} satisfies Theme;
