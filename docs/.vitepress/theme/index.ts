import { useData, withBase } from 'vitepress'
import DefaultTheme from 'vitepress/theme'
import { h } from 'vue'
import './style.css'

export default {
  extends: DefaultTheme,
  Layout() {
    const { page } = useData()
    if (!page.value.isNotFound) return h(DefaultTheme.Layout)

    // The default locale menu builds alternate URLs from the missing path.
    return h('main', { class: 'site-not-found' }, [
      h('h1', '404'),
      h('a', { href: withBase('/'), lang: 'zh-CN' }, '返回中文首页'),
      h('a', { href: withBase('/en/'), lang: 'en-US' }, 'English home'),
    ])
  },
}
