<script setup lang="ts">
import { useData, withBase } from 'vitepress'
import { computed } from 'vue'
import { agents, copy, features, showcases } from './home'

const repository = 'https://github.com/tangoui/ohtty'
const { localeIndex } = useData()
const language = computed(() => (localeIndex.value === 'en' ? 'en' : 'zh'))
const text = computed(() => copy[language.value])

function docLink(page: string) {
  const prefix = language.value === 'en' ? '/en' : ''
  return withBase(`${prefix}/${page}.html`)
}
</script>

<template>
  <div class="site-home">
    <section class="site-home-hero" aria-labelledby="home-title">
      <div class="site-home-intro">
        <span class="site-home-version">v0.1 · macOS · AGPL-3.0</span>
        <h1 id="home-title">
          {{ text.hero.title }}<br />
          <span>{{ text.hero.highlight }}</span>
        </h1>
        <p class="site-home-summary">{{ text.hero.description }}</p>
        <div class="site-home-actions">
          <a class="site-home-download" :href="`${repository}/releases`">{{ text.hero.download }}</a>
          <a :href="docLink('quick-start')">{{ text.hero.start }} <span aria-hidden="true">→</span></a>
        </div>
        <a class="site-home-build" :href="docLink('development')">{{ text.hero.build }} <code>tan build</code></a>
      </div>
      <img
        class="site-home-shot site-home-hero-shot"
        :src="withBase('/screenshots/hero-dark.webp')"
        :alt="text.hero.screenshot"
        width="2280"
        height="1440"
        fetchpriority="high"
      />
    </section>

    <section class="site-home-agents" aria-labelledby="home-tools">
      <h2 id="home-tools">{{ text.tools }}</h2>
      <ul role="list">
        <li v-for="agent in agents" :key="agent.name">
          <img :src="agent.icon" width="22" height="22" alt="" decoding="async" />
          {{ agent.name }}
        </li>
        <li class="site-home-more-agents">
          <a :href="docLink('guide/chat')" :aria-label="text.moreTools">+37</a>
        </li>
      </ul>
    </section>

    <section id="features" class="site-home-features" :aria-label="text.features">
      <div v-for="feature in showcases" :key="feature.image" class="site-home-feature">
        <div>
          <p class="site-home-kicker">{{ feature[language].label }}</p>
          <h2>{{ feature[language].title[0] }}<br />{{ feature[language].title[1] }}</h2>
          <p class="site-home-detail">{{ feature[language].description }}</p>
        </div>
        <img
          class="site-home-shot"
          :src="withBase(`/screenshots/${feature.image}`)"
          :alt="feature[language].screenshot"
          :width="feature.width"
          :height="feature.height"
          loading="lazy"
          decoding="async"
        />
      </div>

      <ul class="site-home-grid" role="list">
        <li v-for="feature in features" :key="feature.guide">
          <a :href="docLink(`guide/${feature.guide}`)">
            <strong>{{ feature[language][0] }}</strong>
            <span>{{ feature[language][1] }}</span>
          </a>
        </li>
      </ul>
    </section>

    <footer class="site-home-footer">
      <div>
        <span>ohtty · <a :href="`${repository}/blob/main/LICENSE`">AGPL-3.0</a></span>
        <span>
          <a :href="docLink('quick-start')">{{ text.docs }}</a>
          <a :href="repository">GitHub</a>
          <a :href="`${repository}/issues`">{{ text.feedback }}</a>
        </span>
      </div>
    </footer>
  </div>
</template>
