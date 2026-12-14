<template>
  <a class="brand" href="#home"><img src="../assets/mark.svg" alt="" width="40" height="37">WackyBooks</a>
</template>

<style scoped>
.brand { display: inline-flex; align-items: center; gap: 10px; color: var(--accent-dark); font: 700 26px/1 Georgia, 'Noto Serif', serif; letter-spacing: -.9px; }
:global(.dark .brand img) { filter: brightness(1.9) saturate(.6); }
@media (max-width: 740px) {
  .brand { font-size: 21px; gap: 7px; }
  .brand img { width: 32px; height: auto; }
}
</style>
