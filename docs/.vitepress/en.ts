/*
 *    Copyright 2027 Han Li and contributors
 *
 *    Licensed under the Apache License, Version 2.0 (the "License");
 *    you may not use this file except in compliance with the License.
 *    You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *    Unless required by applicable law or agreed to in writing, software
 *    distributed under the License is distributed on an "AS IS" BASIS,
 *    WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *    See the License for the specific language governing permissions and
 *    limitations under the License.
 */

import {DefaultTheme, defineConfig} from 'vitepress'

export const en= defineConfig({
    lang: 'en',
    description: 'The Multiple SDK Version Manager',

    themeConfig: {
        nav: nav(),
        sidebar: sidebar(),
        editLink: {
            pattern: 'https://github.com/version-fox/vfox/edit/main/docs/:path',
            text: 'Edit this page on GitHub'
        },
        footer: {
            message: 'Released under the Apache 2.0 License.',
            copyright: 'Copyright © 2023-present Han Li'
        }
    }
})

function nav(): DefaultTheme.NavItem[] {
    return [
        {text: 'Home', link: '/'},
        {text: 'Documentation', link: '/guides/intro'},
        {text: 'FAQ', link: '/guides/faq'},
        {text: 'Available Plugins', link: '/plugins/available'},
        {text: 'Contributors', link: '/contributors/'},
    ]
}

function sidebar(): DefaultTheme.Sidebar {
    return [
        {
            text: 'Guide',
            items: [
                {text: 'What is vfox?', link: '/guides/intro'},
                {text: 'Quick Start', link: '/guides/quick-start'},
                {text: 'Configuration', link: '/guides/configuration'},
                {text: 'Multi-User Sharing', link: '/guides/multi-user-sharing'},
                {text: 'Uninstallation', link: '/guides/uninstallation'},
                {text: 'FAQ', link: '/guides/faq'},
            ]
        },
        {
            text: 'Usage',
            items: [
                {text: 'Core', link: '/usage/core-commands'},
                {text: 'Plugins', link: '/usage/plugins-commands'},
                {text: 'All Commands', link: '/usage/all-commands'},
            ]
        },
        {
            text: 'Plugins',
            items: [
                {
                    text: 'Authors',
                    items:[
                        {text: 'Create a Plugin', link: '/plugins/create/howto'},
                        {text: 'Test and Debug', link: '/plugins/create/testing'},
                        {text: 'How to publish a plugin?', link: '/plugins/create/howto_registry'},
                        {text: 'Plugin Template', link: 'https://github.com/version-fox/vfox-plugin-template'},
                    ]
                },
                {
                    text: 'Library',
                    items:[
                        {text: 'http', link: '/plugins/library/http'},
                        {text: 'html', link: '/plugins/library/html'},
                        {text: 'json', link: '/plugins/library/json'},
                        {text: 'strings', link: '/plugins/library/strings'},
                        {text: 'archiver', link: '/plugins/library/archiver'},
                        {text: 'cache', link: '/plugins/library/cache'},
                        {text: 'fs', link: '/plugins/library/fs'},
                        {text: 'managers', link: '/plugins/library/managers'},
                        {text: 'process', link: '/plugins/library/process'},
                        {text: 'version', link: '/plugins/library/version'},
                    ]
                },

                {text: 'Available Plugins', link: '/plugins/available'},
            ]
        },
        {
            text: 'Misc',
            items: [
                {text: 'MSIX Bundle', link: '/guides/msix'},
            ]
        },
    ]
}
