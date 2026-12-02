import { defineConfig } from 'vitepress'

const repository = 'https://github.com/tangoui/ohtty'
const base = '/ohtty/'
const logo = '/ohtty-icon.png'

const guides = {
  zh: [
    ['会话与分屏', 'sessions'],
    ['Agent 与命令提醒', 'attention'],
    ['AI 聊天与接续', 'chat'],
    ['SSH 与远程文件', 'ssh'],
    ['Git 与文件', 'git-files'],
    ['设置与外观', 'settings'],
    ['提醒钩子', 'hooks'],
  ],
  en: [
    ['Sessions and splits', 'sessions'],
    ['Agent and command alerts', 'attention'],
    ['AI chat and handoff', 'chat'],
    ['SSH and remote files', 'ssh'],
    ['Git and files', 'git-files'],
    ['Settings and appearance', 'settings'],
    ['Notification hooks', 'hooks'],
  ],
}

function navigation(locale: 'zh' | 'en') {
  const english = locale === 'en'
  const prefix = english ? '/en' : ''
  const link = (text: string, path: string) => ({ text, link: prefix + path })
  const start = link(english ? 'Quick start' : '快速开始', '/quick-start')
  const guide = link(english ? 'Guide' : '使用指南', '/guide/sessions')
  const faq = link(english ? 'FAQ' : '常见问题', '/faq')
  const development = link(english ? 'Development' : '构建与开发', '/development')
  const changelog = link(english ? 'Changelog' : '更新日志', '/changelog')

  return {
    nav: [
      link(english ? 'Features' : '功能', '/#features'),
      { ...start, text: english ? 'Docs' : '文档', activeMatch: `^${prefix}/(?:quick-start|guide|faq|development)` },
      changelog,
    ],
    sidebar: [
      { text: english ? 'Get started' : '开始使用', items: [start, faq] },
      {
        text: guide.text,
        items: guides[locale].map(([title, page]) => link(title, '/guide/' + page)),
      },
      { text: english ? 'Project' : '项目', items: [development, changelog] },
    ],
    outline: { label: english ? 'On this page' : '本页内容' },
    docFooter: {
      prev: english ? 'Previous page' : '上一页',
      next: english ? 'Next page' : '下一页',
    },
  }
}

export default defineConfig({
  title: 'ohtty',
  description: '让多个编程 Agent 在分屏终端中并行工作',
  base,
  appearance: 'dark',
  head: [['link', { rel: 'icon', type: 'image/png', href: base + logo.slice(1) }]],
  srcExclude: ['superpowers/**', 'reports/**', 'internal/**', 'rename-upgrade.md'],
  themeConfig: {
    logo: { src: logo, alt: '' },
    socialLinks: [{ icon: 'github', link: repository }],
  },
  locales: {
    root: {
      label: '简体中文',
      lang: 'zh-CN',
      themeConfig: {
        ...navigation('zh'),
        langMenuLabel: '切换语言',
        sidebarMenuLabel: '菜单',
        returnToTopLabel: '回到顶部',
        darkModeSwitchLabel: '主题',
      },
    },
    en: {
      label: 'English',
      lang: 'en-US',
      description: 'A terminal workspace for running coding agents side by side',
      themeConfig: navigation('en'),
    },
  },
})
