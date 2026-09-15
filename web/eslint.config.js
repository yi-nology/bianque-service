// 扁鹊控制台 ESLint（flat config，eslint9 + typescript-eslint + react-hooks）。
// 定位：接入门禁的最小集——正确性规则报错、风格类不引入（prettier 不在本仓范围）。
// 运行：pnpm lint（CI 前置）；修复优先 eslint --fix。
import js from '@eslint/js'
import tseslint from 'typescript-eslint'
import reactHooks from 'eslint-plugin-react-hooks'
import reactRefresh from 'eslint-plugin-react-refresh'

export default tseslint.config(
  { ignores: ['dist', 'node_modules', 'coverage'] },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    files: ['**/*.{ts,tsx}'],
    plugins: { 'react-hooks': reactHooks, 'react-refresh': reactRefresh },
    rules: {
      ...reactHooks.configs.recommended.rules,
      'react-refresh/only-export-components': 'off', // store/hook 与组件同文件是本仓惯例
      '@typescript-eslint/no-unused-vars': ['error', { argsIgnorePattern: '^_', varsIgnorePattern: '^_' }],
      '@typescript-eslint/no-explicit-any': 'off', // 存量面大，渐进收口（tsc 已有 strict 面）
    },
  },
)
