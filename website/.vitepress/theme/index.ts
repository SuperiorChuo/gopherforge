import DefaultTheme from 'vitepress/theme'
import { withBase, type Theme } from 'vitepress'
import { h } from 'vue'
import HeroForge from './components/HeroForge.vue'
import HomeJourney from './components/HomeJourney.vue'
import HomeShowcase from './components/HomeShowcase.vue'
import DocPath from './components/DocPath.vue'
import NotFound from './components/NotFound.vue'
import TopologyDiagram from './components/TopologyDiagram.vue'
import './styles/foundation.css'
import './styles/home.css'
import './styles/docs.css'
import './styles/responsive.css'

export default {
  extends: DefaultTheme,
  enhanceApp({ app }) {
    app.component('TopologyDiagram', TopologyDiagram)
  },
  Layout: () =>
    h(DefaultTheme.Layout, null, {
      'nav-bar-title-before': () =>
        h('img', {
          class: 'gopherforge-nav-mark',
          src: withBase('/brand/gopherforge-mark.svg'),
          alt: '',
          width: 31,
          height: 34,
        }),
      'home-hero-before': () => h(HeroForge),
      'home-features-after': () => [h(HomeJourney), h(HomeShowcase)],
      'doc-before': () => h(DocPath),
      'not-found': () => h(NotFound),
    }),
} satisfies Theme
