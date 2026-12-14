<script setup>
import { computed, ref } from 'vue';
import { useElementSize } from '@vueuse/core';

const props = defineProps({ banner: Boolean });
const scene = ref(null);
const { width, height } = useElementSize(scene);

// Compensate for the stretched landscape so the moon and foreground keep their proportions.
const layout = computed(() => {
  const w = width.value || 1600, h = height.value || 960;
  const ratio = h * 1600 / (w * 960);
  const portrait = !props.banner && w <= 740;
  const moonX = props.banner ? 1030 : portrait ? 890 : Math.min(343, 400 - 428 * 400 / w);
  const moonY = props.banner ? 326 : portrait ? (h < 740 ? 125 : 148) : 302;
  const radius = props.banner ? 127 : portrait ? (h < 740 ? 32 : 38) : Math.min(86, moonX * .58 / ratio);
  const boatX = props.banner ? 1150 : portrait ? 580 : moonX + 62;
  const boatY = portrait ? 854 : 787;
  const boatSize = props.banner ? 2.75 : portrait ? .68 : Math.min(1.15, .005 * (w - 428) / ratio);
  const branchSize = props.banner ? Math.min(2.36, 1.09 / ratio) : portrait ? Math.min(.49, 1.4 / ratio) : Math.min(1.14, 1.7 / ratio);
  const branchY = props.banner ? 272 - 236 * branchSize : portrait ? 15 : 12;
  return { ratio, moonX, moonY, radius, boatX, boatY, boatSize, branchSize, branchY, portrait };
});

// Fixed seed keeps individual petals, stars and reflections still on resize.
let seed = 31;
function random() {
  seed = seed * 16807 % 2147483647;
  return seed / 2147483647;
}
const stars = Array.from({ length: 83 }, () => ({
  cx: random() * 1600, cy: random() * 430, r: .6 + random() * 1.35, opacity: .2 + random() * .6,
}));
const ripples = Array.from({ length: 160 }, () => {
  const y = random();
  return { x: random() * 1600, y: 631 + y * 330, width: 9 + random() * (40 + y * 99), height: .65 + y * 1.4, opacity: .04 + random() * .22 };
});
const silver = Array.from({ length: 160 }, () => {
  const y = random(), spread = 30 + y * 127;
  const x = (random() + random() - 1) * spread;
  return { cx: x, cy: 635 + y * 340, rx: 1 + random() * (14 + y * 28), ry: .5 + random() * (1.5 + y), opacity: (.38 + random() * .6) * (1 - Math.abs(x) / spread) };
});

// Each cluster sits at a fork or a tip of the flowering peach bough.
const sprays = [
  [7, 179, 22], [53, 203, 20], [99, 232, 16], [154, 239, 12], [200, 275, 17],
  [249, 264, 12], [284, 247, 11], [319, 241, 7], [346, 260, 5], [393, 266, 3],
  [137, 176, 9], [170, 155, 8], [213, 137, 5], [245, 104, 3], [94, 301, 11],
  [129, 331, 8], [172, 362, 6], [190, 395, 3], [58, 344, 10], [78, 383, 6],
  [19, 429, 5],
];
const flowers = sprays.flatMap(([x, y, count]) => Array.from({ length: count }, (_, i) => {
  const size = .31 + random() * .8;
  const a = i * 2.4, d = Math.sqrt(i) * 8;
  const color = ['#f6aab6', '#f4c6c8', '#fff3e6', '#ee96aa', '#ffdcd7'][Math.floor(random() * 5)];
  return {
    transform: 'translate(' + (-x + d * Math.cos(a)) + ' ' + (y + d * Math.sin(a)) + ') rotate(' + random() * 360 + ') scale(' + size + ')',
    fill: color, opacity: .66 + random() * .34,
  };
}));
const petals = Array.from({ length: 30 }, () => ({
  transform: 'translate(' + (-random() * 425) + ' ' + (242 + random() * 450) + ') rotate(' + random() * 360 + ') scale(' + (.38 + random() * .72) + ')',
  opacity: .45 + random() * .5,
}));
</script>

<template>
  <svg ref="scene" aria-hidden="true" class="landscape" viewBox="0 0 1600 960" preserveAspectRatio="none" xmlns="http://www.w3.org/2000/svg">
    <title>春江花月夜</title>
    <defs>
      <linearGradient id="night" x2="0" y2="1">
        <stop stop-color="var(--sky)" /><stop offset=".35" stop-color="var(--haze)" />
        <stop offset=".59" stop-color="var(--mist)" /><stop offset=".67" stop-color="var(--horizon)" />
        <stop offset=".8" stop-color="var(--river)" /><stop offset="1" stop-color="var(--depth)" />
      </linearGradient>
      <linearGradient id="mountains" x2="0" y2="1">
        <stop stop-color="#254a62" /><stop offset=".74" stop-color="#52818c" /><stop offset="1" stop-color="#8bb0b1" stop-opacity=".04" />
      </linearGradient>
      <linearGradient id="shore" x2="0" y2="1">
        <stop stop-color="#123349" /><stop offset="1" stop-color="#326778" />
      </linearGradient>
      <radialGradient id="halo">
        <stop stop-color="#fffada" stop-opacity=".95" /><stop offset=".27" stop-color="#fff3d1" stop-opacity=".42" />
        <stop offset=".57" stop-color="#fcf7df" stop-opacity=".16" /><stop offset="1" stop-color="#fdfcf0" stop-opacity="0" />
      </radialGradient>
      <radialGradient id="lamp">
        <stop stop-color="#fff0b6" /><stop offset=".3" stop-color="#ffb654" stop-opacity=".78" /><stop offset="1" stop-color="#ff8f43" stop-opacity="0" />
      </radialGradient>
      <filter id="brush" x="-8%" y="-18%" width="116%" height="136%" color-interpolation-filters="sRGB">
        <feTurbulence type="fractalNoise" baseFrequency=".012 .025" numOctaves="4" result="grain" />
        <feDisplacementMap in="SourceGraphic" in2="grain" scale="38" xChannelSelector="R" yChannelSelector="G" />
      </filter>
      <path id="ridge" d="M-350 615Q-230 584-185 532L-134 489-103 452-78 436-57 403-24 395 6 369 54 385 81 372 127 402 175 415 203 436 239 428 264 449 297 458 322 488 368 507 421 516 454 540 527 545 558 559 608 564 651 579 747 596 808 615Z" />
      <path id="petal" d="M0 0C-5-2-7-8-2-10L0-9Q5-13 5-7Q5-3 0 0Z" />
      <g id="blossom">
        <use v-for="i in 5" :key="i" href="#petal" :transform="'rotate(' + i * 72 + ')'" />
        <path fill="#b22e56" opacity=".65" d="M0-6 1-1 5-3 2 0 5 3 1 2 0 5-1 2-5 3-2 0-5-3-1-1Z"/>
        <circle r="1.5" fill="#fff3b8" />
      </g>
      <path id="reed" d="M0 0Q-5-40-30-66Q-6-48 0-21Q-3-77 20-108Q0-66 4-28Q14-60 46-73Q12-51 4 0Z" />
    </defs>
    <rect width="1600" height="960" fill="url(#night)" />
    <g fill="#fcf9dd">
      <ellipse v-for="(star,i) in stars" :key="i" :cx="star.cx" :cy="star.cy" :rx="star.r * layout.ratio" :ry="star.r" :opacity="star.opacity"/>
    </g>
    <g :transform="'translate(' + layout.moonX + ' ' + layout.moonY + ') scale(' + layout.ratio * layout.radius + ' ' + layout.radius + ')'">
      <circle r="4.7" fill="url(#halo)" />
      <circle r="1.55" fill="url(#halo)" />
      <circle r="1" fill="#fffbe6" />
    </g>
    <g fill="#fff2db" opacity=".29">
      <path d="M-20 346Q35 334 95 339T219 352L424 357Q251 359 202 354T-20 351ZM-20 372Q38 368 95 372L298 377 142 377Z" />
      <path d="M710 388Q766 380 829 386T979 396L1122 399Q960 403 882 398T710 388ZM1200 311Q1271 302 1328 309L1550 316Q1350 317 1200 311Z" />
    </g>
    <g filter="url(#brush)" class="ranges">
      <g fill="url(#mountains)" opacity=".48">
        <use href="#ridge" transform="translate(520 -47) scale(.93 1.1)" />
        <use href="#ridge" transform="translate(749 -81) scale(-.76 1.15)" />
        <use href="#ridge" transform="translate(1690 -113) scale(-.85 1.22)" />
      </g>
      <g fill="url(#mountains)" opacity=".8">
        <use href="#ridge" transform="translate(-35 -102) scale(.66 1.22)" />
        <use href="#ridge" transform="translate(1635 -66) scale(-.84 1.17)" />
        <use href="#ridge" transform="translate(548 184) scale(.62 .73)" />
      </g>
      <path fill="url(#shore)" opacity=".85" d="M-25 429 41 456 69 502 126 520 204 594 316 623 399 644H-25ZM1620 406 1519 472 1470 534 1421 549 1372 582 1252 615 1170 635H1620Z"/>
      <path fill="#184256" opacity=".82" d="M-25 519Q48 538 81 582L180 644 269 663H-25ZM1630 496 1549 555 1450 590 1366 640 1264 657 1630 670Z"/>
    </g>
    <path fill="#c3ded8" opacity=".17" d="M0 631Q260 647 507 629T1086 631Q1244 637 1600 614V651Q1090 644 781 646T0 647Z"/>
    <g fill="#c8e4df"><rect v-for="(line,i) in ripples" :key="i" v-bind="line" rx="1.5" /></g>
    <g :transform="'translate(' + layout.moonX + ' 0) scale(' + layout.ratio * (banner ? 1.9 : layout.portrait ? .55 : 1) + ' 1)'">
      <ellipse cx="0" cy="702" rx="105" ry="384" fill="url(#halo)" opacity=".5"/>
      <g fill="#fff9da"><ellipse v-for="(line,i) in silver" :key="i" v-bind="line" /></g>
    </g>
    <g :transform="'translate(' + layout.boatX + ' ' + layout.boatY + ') scale(' + layout.ratio * layout.boatSize + ' ' + layout.boatSize + ')'" fill="#0b2432">
      <path d="M-72-15Q-41-5 49-10L73-18Q65-2 49 0H-45Q-59 0-72-15M-44-9Q-39-34-23-34H7Q-6-31-8-8ZM5-34Q19-31 18-8H14Q14-28 5-34" />
      <path d="M-34-10Q-32-26-24-32M-18-9Q-16-25-9-31M-61-9Q0-4 59-10" stroke="#b2b9a9" stroke-width=".8" fill="none" opacity=".65"/>
      <path d="M27-10 30-27 34-31 38-28 43-11M22-31 34-38 44-32ZM27-25 15-19 29-22Z" />
      <path d="M24-33 62 7M-48-15V-34H-38" stroke="#102739" stroke-width="1.6" />
      <circle cx="-44" cy="-26" r="19" fill="url(#lamp)" />
      <rect x="-48" y="-31" width="8" height="10" rx="3" fill="#ffcf72" />
      <path d="M-83 4H74L-14 7ZM-56 10H35L-6 13ZM-35 17H20L-11 19Z" opacity=".5" />
      <path d="M-55 6H-33L-47 8ZM-49 12H-36L-44 14ZM-55 18H-40L-46 20ZM-47 24H-37L-42 25Z" fill="#ffca7b"/>
    </g>
    <g fill="#0e3042">
      <path d="M-40 755 30 775 95 816 177 834 118 842 238 855H-40ZM1640 684 1518 739 1458 739 1391 759 1309 773 1388 779 1252 792H1640Z" opacity=".77" filter="url(#brush)" />
      <path d="M-12 836Q87 847 143 913L316 960H-12ZM1624 800Q1573 850 1491 866L1407 925 1213 960H1624Z" />
      <use v-for="i in 18" :key="i" href="#reed" :transform="'translate(' + (1600 - i * 10) + ' ' + (831 + i * 6) + ') scale(' + layout.ratio * (.35 + .58 * (i % 4) / 3) + ' ' + (.55 + .88 * (i % 5) / 4) + ')'" />
    </g>
    <g :transform="'translate(1600 ' + layout.branchY + ') scale(' + layout.ratio * layout.branchSize + ' ' + layout.branchSize + ')'">
      <g fill="#1b2937">
        <path d="M30 141Q-12 177-54 185L-102 221-161 232-202 269-245 260-289 244-319 241-285 252-237 271-197 281-151 248-87 241-43 211 30 199Z"/>
        <path d="M-86 234-118 199-135 171-173 152-212 137-238 111-214 141-169 160-138 180-108 236ZM-59 199-59 273-97 302-135 328-170 359-193 399-166 366-125 335-90 311-48 277-45 196ZM-268 256Q-324 234-394 265L-342 255-313 261-342 252-286 253Z"/>
        <path d="M17 252-39 301-62 350-81 388-55 352-34 312-21 371-20 435-13 379-25 299 14 284Z"/>
      </g>
      <path d="M-111 227Q-140 247-182 259L-153 243ZM-189 276Q-224 263-247 269L-216 272ZM-135 329Q-154 326-166 337L-146 334Z" fill="#1e4350" />
      <use v-for="(flower,i) in flowers" :key="i" href="#blossom" v-bind="flower" />
      <g fill="#ffd2d0"><use v-for="(petal,i) in petals" :key="i" href="#petal" v-bind="petal" /></g>
    </g>
  </svg>
</template>

<style scoped>
.landscape {
  display: block;
  width: 100%;
  height: 100%;
  pointer-events: none;
  --sky: #112d49;
  --haze: #4d7996;
  --mist: #98b8bf;
  --horizon: #b6cdca;
  --river: #548599;
  --depth: #163e54;
}
:global(.dark .landscape) {
  --sky: #071527;
  --haze: #264765;
  --mist: #537990;
  --horizon: #7b9eac;
  --river: #305773;
  --depth: #0c2036;
}
:global(.dark .landscape .ranges) { filter: url(#brush) brightness(.72); }
</style>
