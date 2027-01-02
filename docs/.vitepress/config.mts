// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

import { defineConfig } from 'vitepress'
import { en } from './en'
import { zh } from './zh'
import { tabsMarkdownPlugin } from 'vitepress-plugin-tabs'

// https://vitepress.dev/reference/site-config
export default defineConfig({
  title: "vfox",
  markdown: {
    config: (md) => {
      md.use(tabsMarkdownPlugin)
    }
  },
  vue: {
    template: {
      compilerOptions: {
        // The controls of the contributors page are web components.
        isCustomElement: (tag) => tag.startsWith('m3e-')
      }
    }
  },
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/logo.svg' }],
    ['link', { rel: 'icon', type: 'image/png', href: '/logo.png' }],
    ['meta', { property: 'og:type', content: 'website' }],
    ['meta', { property: 'og:title', content: 'vfox | The Multiple SDK Version Manager' }],
    ['meta', { property: 'og:site_name', content: 'vfox' }],
    [
      'script',
      { type: 'text/javascript' },
      `(function(c,l,a,r,i,t,y){
        c[a]=c[a]||function(){(c[a].q=c[a].q||[]).push(arguments)};
        t=l.createElement(r);t.async=1;t.src="https://www.clarity.ms/tag/"+i;
        y=l.getElementsByTagName(r)[0];y.parentNode.insertBefore(t,y);
    })(window, document, "clarity", "script", "lh37utcspd");`
    ]
  ],
  locales: {
    root: {
      label: 'English',
      ...en
    },
    'zh-hans': {
      label: '简体中文',
      ...zh
    }
  },
  themeConfig: {
    // https://vitepress.dev/reference/default-theme-config
    search: {
      provider: "local",
    },
    logo: "/logo.png",
    socialLinks: [
      { icon: 'github', link: 'https://github.com/version-fox/vfox' }
    ],
  },
})

