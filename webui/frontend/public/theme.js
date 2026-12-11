// Sets the theme class before first paint, so the page never flashes the wrong one.
(function () {
  var stored = null
  try { stored = localStorage.getItem('theme') } catch (e) {}
  var dark = stored === 'dark' || (stored !== 'light' && window.matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.classList.toggle('dark', dark)
  var meta = document.querySelector('meta[name="theme-color"]')
  if (meta) meta.setAttribute('content', dark ? '#0B0E0D' : '#F5FAF7')
})()
