import { useEffect, useState, type CSSProperties } from 'react';
import { api, type Settings } from './api';

/** Accent colours offered in Settings; an empty value is the app's own gold. */
export const accents: [string, string][] = [
  ['Gold', ''], ['Odoo', '#714b67'], ['Teal', '#0e7c86'], ['Blue', '#2563eb'],
  ['Green', '#2f855a'], ['Rust', '#c2410c'], ['Pink', '#db2777'], ['Graphite', '#4b5563'],
];

type RGB = [number, number, number];
const rgb = (hex: string): RGB => hex.slice(1).match(/../g)!.map(x => parseInt(x, 16)) as RGB;
const luminance = (c: RGB) => c.map(v => (v /= 255) <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((a, v, i) => a + v * [.2126, .7152, .0722][i], 0);
const contrast = (a: number, b: number) => (Math.max(a, b) + .05) / (Math.min(a, b) + .05);
const mix = (c: RGB, to: RGB, k: number): RGB => c.map((v, i) => Math.round(v + (to[i] - v) * k)) as RGB;
const css = (c: RGB) => `rgb(${c.join(' ')})`;

/**
 * The colour tokens an accent replaces: buttons and the logo take the colour itself, with dark or white
 * text, whichever reads better; text and focus rings take a shade readable on the theme's cards.
 */
export function accentTokens(accent: string, dark: boolean): Record<string, string> {
  if (!/^#[0-9a-f]{6}$/i.test(accent)) return {};
  const c = rgb(accent);
  const l = luminance(c);
  const toward: RGB = dark ? [255, 255, 255] : [0, 0, 0];
  const surface = luminance(dark ? [28, 29, 34] : [255, 255, 255]);
  let ink = c;
  for (let i = 0; i < 20 && contrast(luminance(ink), surface) < 4.5; i++) ink = mix(ink, toward, .12);
  return {
    '--primary': accent,
    '--primary-hover': css(mix(c, toward, .12)),
    '--on-primary': contrast(l, 0) >= contrast(l, 1) ? '#16171D' : '#FFFFFF',
    '--primary-ink': css(ink),
    '--tint-bg': `color-mix(in srgb, ${accent} ${dark ? 24 : 14}%, var(--surface))`,
    '--tint-ink': css(ink),
  };
}

// Backgrounds are one-colour SVG tiles used as masks, so they take the accent and follow the theme.
const tile = (w: number, h: number, body: string) =>
  `url("data:image/svg+xml,${encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}" fill="none" stroke="#000" stroke-width="3" stroke-linecap="round">${body}</svg>`)}")`;
const text = (lines: string[], x: number, y: number) =>
  `<g fill="#000" stroke="none" font-family="monospace" font-size="16">${lines.map((t, i) => `<text x="${x}" y="${y + i * 26}" xml:space="preserve">${t.replace(/&/g, '&amp;').replace(/</g, '&lt;')}</text>`).join('')}</g>`;
const circles = (points: number[][], r: number) => points.map(([x, y]) => `<circle cx="${x}" cy="${y}" r="${r}"/>`).join('');

export const backgrounds: { key: string; label: string; size?: number; image?: string }[] = [
  { key: 'none', label: 'None' },
  { key: 'code', label: 'Code', size: 600, image: tile(600, 380, text([
    'class PosSession(models.Model):',
    '    _inherit = "pos.session"',
    '',
    '    def _load_pos_data(self, data):',
    '        result = super()._load_pos_data(data)',
    '        return result',
    '',
    'export class ProductScreen extends Component {',
    '    static template = "point_of_sale.ProductScreen";',
    '    setup() { this.pos = usePos(); }',
    '}',
    '',
    '$ git rebase odoo/master',
  ], 20, 32)) },
  { key: 'graph', label: 'Git graph', size: 420, image: tile(420, 360,
    '<path d="M60 0v360M60 60c0 50 80 30 80 90v60c0 50-80 30-80 90M260 0v360M260 100c0 50 90 30 90 90v170"/>'
    + `<g fill="#000">${circles([[60, 60], [140, 150], [140, 210], [60, 300], [260, 100], [350, 190], [350, 290], [260, 230]], 9)}</g>`) },
  { key: 'rings', label: 'Odoo rings', size: 300, image: tile(300, 300,
    circles([[60, 60], [210, 90], [120, 200], [260, 250]], 34) + circles([[150, 40], [40, 260]], 16)) },
  { key: 'dots', label: 'Dots', size: 28, image: tile(28, 28, '<circle cx="14" cy="14" r="2" fill="#000" stroke="none"/>') },
];

/** Puts the accent tokens on the page, or takes them away for the default gold. */
export function useAccent(accent: string, dark: boolean) {
  useEffect(() => {
    const root = document.documentElement;
    const tokens = accentTokens(accent, dark);
    for (const key of Object.keys(accentTokens('#000000', dark))) root.style.removeProperty(key);
    for (const [key, value] of Object.entries(tokens)) root.style.setProperty(key, value);
  }, [accent, dark]);
}

/** The picture saved as background, loaded again when version changes. */
export function usePicture(version: number) {
  const [picture, setPicture] = useState('');
  useEffect(() => {
    let current = true;
    void api().Background().then(p => { if (current) setPicture(p); }).catch(() => {});
    return () => { current = false; };
  }, [version]);
  return picture;
}

/** The layer behind the window: a pattern in the accent colour, or your picture. */
export function Backdrop({ settings, picture }: { settings: Settings; picture: string }) {
  const style = backdropStyle(settings.Background, picture, settings.BackgroundStrength);
  return style ? <div className={'backdrop ' + (settings.Background === 'photo' ? 'photo' : 'pattern')} style={style} aria-hidden="true"/> : null;
}
export const hasBackdrop = (s: Settings | undefined, picture: string) => !!s && !!backdropStyle(s.Background, picture, s.BackgroundStrength);
function backdropStyle(key: string, picture: string, strength: number, preview = false): CSSProperties | undefined {
  const opacity = preview ? undefined : (strength || 12) / 100;
  if (key === 'photo') return picture ? { backgroundImage: `url("${picture}")`, opacity } : undefined;
  const pattern = backgrounds.find(b => b.key === key);
  if (!pattern?.image) return undefined;
  return { ['--mask' as string]: pattern.image, ['--size' as string]: (preview ? Math.round(pattern.size! / 3) : pattern.size) + 'px', opacity } as CSSProperties;
}

/** Downsizes a picture to 1920 pixels as a JPEG data URL, so it stays light to keep and to draw. */
async function shrink(file: File): Promise<string> {
  const bitmap = await createImageBitmap(file);
  const k = Math.min(1, 1920 / Math.max(bitmap.width, bitmap.height));
  const canvas = document.createElement('canvas');
  canvas.width = Math.round(bitmap.width * k);
  canvas.height = Math.round(bitmap.height * k);
  const context = canvas.getContext('2d')!;
  context.fillStyle = '#fff';
  context.fillRect(0, 0, canvas.width, canvas.height);
  context.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
  return canvas.toDataURL('image/jpeg', .85);
}

/** Colour and background rows of the Appearance card in Settings. */
export function AppearanceRows({ value, set, picture, pictureSaved }: { value: Settings; set: (s: Settings) => void; picture: string; pictureSaved: () => void }) {
  const [problem, setProblem] = useState('');
  const custom = !!value.Accent && !accents.some(([, hex]) => hex === value.Accent);
  return <>
    <div className="settingRow"><span className="settingLabel">Colour</span>
      <div className="settingControl">
        <div className="swatches" role="radiogroup" aria-label="Colour">
          {accents.map(([name, hex]) => <button type="button" role="radio" key={name} aria-checked={value.Accent === hex} className={'swatch' + (value.Accent === hex ? ' on' : '')} onClick={() => set({...value, Accent: hex})}>
            <span className="dot" style={{background: hex || '#F2B124'}}/>{name}</button>)}
          <label className={'swatch' + (custom ? ' on' : '')}><input type="color" aria-label="Custom colour" value={value.Accent || '#f2b124'} onChange={e => set({...value, Accent: e.target.value})}/>Custom</label>
        </div>
        <span className="hint">Used for main buttons, selected items, links and the logo. Text on buttons turns dark or white, whichever reads better.</span>
      </div>
    </div>
    <div className="settingRow"><span className="settingLabel">Background</span>
      <div className="settingControl">
        <div className="backgrounds" role="radiogroup" aria-label="Background">
          {[...backgrounds, ...(picture ? [{ key: 'photo', label: 'Your picture' }] : [])].map(b => <button type="button" role="radio" key={b.key} aria-checked={value.Background === b.key}
            className={'backgroundChoice' + (value.Background === b.key ? ' on' : '')} onClick={() => set({...value, Background: b.key})}>
            <span className={'thumb' + (b.key === 'photo' ? ' photo' : b.key === 'none' ? '' : ' pattern')} style={backdropStyle(b.key, picture, 0, true)}/>{b.label}</button>)}
        </div>
        <div className="row wrap align-end">
          <label className="field"><span className="fieldLabel">Use your own picture</span>
            <input type="file" accept="image/*" onChange={e => {
              const file = e.target.files?.[0];
              e.target.value = '';
              if (!file) return;
              setProblem('');
              void shrink(file).then(url => api().SaveBackground(url)).then(() => {pictureSaved();set({...value, Background: 'photo'});})
                .catch(() => setProblem('That file could not be used as a picture.'));
            }}/></label>
          <label className="field"><span className="fieldLabel">Strength: {value.BackgroundStrength || 12}%</span>
            <input type="range" min={5} max={40} value={value.BackgroundStrength || 12} onChange={e => set({...value, BackgroundStrength: Number(e.target.value)})}/></label>
        </div>
        {problem && <span className="saveError">{problem}</span>}
        <span className="hint">Patterns take the colour above. Cards and terminals stay solid, so text and code stay easy to read.</span>
        <div><button type="button" onClick={() => set({...value, Accent: '', Background: 'none', BackgroundStrength: 12})}>Reset colour and background</button></div>
      </div>
    </div>
  </>;
}
