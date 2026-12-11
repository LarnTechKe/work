/** @type {import('tailwindcss').Config} */
// Ink text on cool, faintly violet surfaces, with one violet accent that marks
// where you are and what to press. Flat throughout: borders separate, shadows do not.
export default {
  content: ['./index.html', './src/**/*.{js,ts,jsx,tsx}'],
  darkMode: 'class',
  theme: {
    extend: {
      fontFamily: {
        sans: ['"Geist Variable"', 'system-ui', 'sans-serif'],
        mono: ['"Geist Mono Variable"', 'ui-monospace', 'SFMono-Regular', 'Menlo', 'monospace'],
      },
      colors: {
        accent: { DEFAULT: '#5B4BE6', light: '#A79DFF', dark: '#4536C9' },
        ink: '#171A2B',
        // Light surfaces (50-200) and text greys (300 and up), all slightly cool.
        gray: {
          50: '#F7F7FB',
          100: '#EFF0F6',
          200: '#E2E4EE',
          300: '#CDD0DC',
          400: '#9A9FB1',
          500: '#6B7084',
          600: '#4C5165',
          700: '#373B4D',
          800: '#222536',
          900: '#141624',
        },
        // Dark surfaces: 950 page, 900 card, 800 divider and hover, 700 strong border.
        neutral: {
          50: '#F5F6FA',
          100: '#ECEDF3',
          200: '#DADCE6',
          300: '#BDC0CF',
          400: '#989CB0',
          500: '#6C7086',
          600: '#494D61',
          700: '#2E3142',
          800: '#1F2130',
          900: '#14151F',
          950: '#0B0C13',
        },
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
