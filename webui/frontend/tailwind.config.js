/** @type {import('tailwindcss').Config} */
// Navy text on green-tinted light surfaces; charcoal surfaces with a green
// accent in dark mode. Flat throughout: borders separate, shadows do not.
export default {
  content: ['./index.html', './src/**/*.{js,ts,jsx,tsx}'],
  darkMode: 'class',
  theme: {
    extend: {
      fontFamily: {
        sans: ['"Plus Jakarta Sans Variable"', 'system-ui', 'sans-serif'],
        mono: ['ui-monospace', 'SFMono-Regular', 'Menlo', 'Consolas', 'monospace'],
      },
      colors: {
        accent: { DEFAULT: '#18D26E', light: '#4ae08e', dark: '#12a557' },
        kPrimary: { DEFAULT: '#10263E', light: '#1a3a5c', dark: '#0a1829' },
        // 50-200 are the green-tinted light surfaces; 300 and up are text greys.
        gray: {
          50: '#F5FAF7',
          100: '#EDF3EF',
          200: '#E1EAE4',
          300: '#d1d5db',
          400: '#9ca3af',
          500: '#6b7280',
          600: '#4b5563',
          700: '#374151',
          800: '#1f2937',
          900: '#111827',
        },
        // Dark surfaces: 950 page, 900 card, 800 divider and hover, 700 strong border.
        neutral: {
          50: '#F5F7F6',
          100: '#ECEFED',
          200: '#DADFDC',
          300: '#BEC5C1',
          400: '#9AA39E',
          500: '#6E7772',
          600: '#4A524D',
          700: '#2F3532',
          800: '#202523',
          900: '#151917',
          950: '#0B0E0D',
        },
        // The summary card in dark mode, and the text that sits on green.
        anchor: '#F3F6F4',
        ink: '#0E1A14',
      },
      fontSize: {
        '2xs': ['0.6875rem', { lineHeight: '1rem' }],
      },
      keyframes: {
        'fade-in': { from: { opacity: '0' }, to: { opacity: '1' } },
        'slide-in-right': { from: { transform: 'translateX(100%)' }, to: { transform: 'translateX(0)' } },
        'slide-in-left': { from: { transform: 'translateX(-100%)' }, to: { transform: 'translateX(0)' } },
        'slide-in-up': { from: { transform: 'translateY(24px)', opacity: '0' }, to: { transform: 'translateY(0)', opacity: '1' } },
      },
      animation: {
        'fade-in': 'fade-in 0.2s ease-out',
        'slide-in-right': 'slide-in-right 0.25s ease-out',
        'slide-in-left': 'slide-in-left 0.25s ease-out',
        'slide-in-up': 'slide-in-up 0.2s ease-out',
      },
    },
  },
  plugins: [],
}
