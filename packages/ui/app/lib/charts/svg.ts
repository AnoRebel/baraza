import type { ChartAdapter, ChartHandle, ChartPoint, ChartSeries, ChartSpec } from "@baraza/types";

/**
 * How each series of a chart is drawn, in the chart and in its key.
 *
 * A colour of the theme, and a stroke of its own for whoever cannot tell the
 * colours apart.
 */
const looks = [
  { colour: "var(--primary)", dashes: "none" },
  { colour: "var(--muted-foreground)", dashes: "6 4" },
  { colour: "var(--success-text)", dashes: "2 3" },
  { colour: "var(--destructive)", dashes: "10 3 2 3" },
] as const;

export function lookOf(series: Pick<ChartSeries, "colour">, index: number) {
  const { colour, dashes } = looks[index % looks.length]!;
  return { colour: series.colour ?? colour, dashes };
}

/**
 * A chart adapter that needs nothing.
 *
 * Plain SVG, no library. It exists for two reasons, and only one of them is
 * about drawing.
 *
 * The first is that the default is alpha software with breaking changes
 * between minors. An application whose only charting is a dependency at that
 * stage has no answer when the dependency moves, and this is the answer: a
 * fallback that is always installable because it is already here.
 *
 * The second is that it holds the interface honest. An adapter interface with
 * one implementation is a description of that implementation wearing a more
 * general name — a second one is what proves a caller never had to know.
 */
export function svgCharts(): ChartAdapter {
  return {
    name: "svg",

    draw(element: HTMLElement, spec: ChartSpec): ChartHandle {
      const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
      element.append(svg);

      let showing = spec;
      const render = () => {
        svg.replaceChildren();
        paint(svg, showing);
      };

      render();

      /*
       * Redrawn when the element resizes.
       *
       * A chart drawn once at whatever width the page happened to be is one
       * that is wrong on every rotation and every window drag.
       */
      const watching = new ResizeObserver(() => render());
      watching.observe(element);

      return {
        update: (next) => {
          showing = next;
          render();
        },
        destroy: () => {
          // Both, in this order: an observer left watching a removed element
          // is exactly the leak this interface exists to prevent.
          watching.disconnect();
          svg.remove();
        },
      };
    },
  };
}

/** The drawable area, leaving room for the axes to have labels. */
const padding = { top: 8, right: 8, bottom: 24, left: 40 };

/**
 * The values the vertical scale names: a few round ones, from at or below the
 * lowest to at or above the highest. Whole ones where only whole ones are drawn.
 */
function scaleOf(values: number[], fromZero: boolean): number[] {
  const lowest = Math.min(...values, ...(fromZero ? [0] : []));
  const highest = Math.max(...values, ...(fromZero ? [0] : []));
  // A flat series still needs a range, or every point lands on one line.
  const rough = (highest - lowest || 1) / 3;
  const size = 10 ** Math.floor(Math.log10(rough));
  let step = [1, 2, 5, 10].map((times) => times * size).find((each) => each >= rough)!;
  if (values.every(Number.isInteger)) step = Math.max(1, step);

  const first = Math.floor(lowest / step);
  const last = Math.max(first + 1, Math.ceil(highest / step));
  // Rounded, since tenths added up are not tenths.
  return Array.from({ length: last - first + 1 }, (_, index) =>
    Number(((first + index) * step).toPrecision(12)),
  );
}

function part(name: string, attributes: Record<string, string | number>): SVGElement {
  const element = document.createElementNS("http://www.w3.org/2000/svg", name);
  for (const [key, value] of Object.entries(attributes)) element.setAttribute(key, String(value));
  return element;
}

function label(text: string, attributes: Record<string, string | number>): SVGElement {
  const element = part("text", { fill: "var(--muted-foreground)", "font-size": 11, ...attributes });
  element.textContent = text;
  return element;
}

function paint(svg: SVGSVGElement, spec: ChartSpec) {
  const width = svg.parentElement?.clientWidth || 320;
  const height = svg.parentElement?.clientHeight || 180;

  svg.setAttribute("viewBox", `0 0 ${width} ${height}`);
  svg.setAttribute("width", "100%");
  svg.setAttribute("height", "100%");

  /*
   * The chart is an image, and what it is of is its alternative text.
   *
   * role="img" with a label, rather than leaving a screen reader to describe
   * a pile of path elements — which it will do, at length, and uselessly.
   */
  svg.setAttribute("role", "img");
  svg.setAttribute("aria-label", spec.describedAs);

  const values = spec.series.flatMap((series) => series.points.map((point) => point.value));
  if (!values.length) return;

  /*
   * Zero is included unless the caller said otherwise, because a chart that
   * starts at its smallest value exaggerates every difference in it.
   */
  const scale = scaleOf(values, spec.fromZero ?? true);
  const lowest = scale[0]!;
  const span = scale.at(-1)! - lowest;

  const plotWidth = width - padding.left - padding.right;
  const plotHeight = height - padding.top - padding.bottom;

  const positionOf = (points: ChartPoint[], index: number) =>
    padding.left +
    (points.length === 1 ? plotWidth / 2 : (index / (points.length - 1)) * plotWidth);

  const heightOf = (value: number) =>
    padding.top + plotHeight - ((value - lowest) / span) * plotHeight;

  for (const value of scale) {
    const y = heightOf(value);
    svg.append(
      part("line", {
        x1: padding.left,
        x2: width - padding.right,
        y1: y,
        y2: y,
        stroke: "var(--border)",
      }),
      label(String(value), { x: padding.left - 8, y: y + 4, "text-anchor": "end" }),
    );
  }

  // The names along the bottom that have room, evenly apart, the last among them.
  const along = spec.series.find((series) => series.points.length)!.points;
  const last = along.length - 1;
  const every = Math.ceil(last / Math.max(1, Math.floor(plotWidth / 110) - 1)) || 1;
  for (let index = last % every; index <= last; index += every) {
    // Those at the ends stay inside the chart.
    const anchor = !last ? "middle" : !index ? "start" : index === last ? "end" : "middle";
    svg.append(
      label(String(along[index]!.at), {
        x: positionOf(along, index),
        y: height - 6,
        "text-anchor": anchor,
      }),
    );
  }

  spec.series.forEach((series, seriesIndex) => {
    const { colour, dashes } = lookOf(series, seriesIndex);

    if (spec.kind === "bar") {
      const barWidth = (plotWidth / series.points.length) * 0.7;

      for (const [index, point] of series.points.entries()) {
        const bar = document.createElementNS("http://www.w3.org/2000/svg", "rect");
        bar.setAttribute("x", String(positionOf(series.points, index) - barWidth / 2));
        bar.setAttribute("y", String(heightOf(point.value)));
        bar.setAttribute("width", String(barWidth));
        bar.setAttribute("height", String(Math.max(0, heightOf(lowest) - heightOf(point.value))));
        bar.setAttribute("fill", colour);
        svg.append(bar);
      }
      return;
    }

    const path = series.points
      .map(
        (point, index) =>
          `${index ? "L" : "M"}${positionOf(series.points, index)},${heightOf(point.value)}`,
      )
      .join(" ");

    if (spec.kind === "area") {
      const area = document.createElementNS("http://www.w3.org/2000/svg", "path");
      const base = heightOf(lowest);
      area.setAttribute(
        "d",
        `${path} L${positionOf(series.points, series.points.length - 1)},${base} ` +
          `L${positionOf(series.points, 0)},${base} Z`,
      );
      area.setAttribute("fill", colour);
      area.setAttribute("opacity", "0.15");
      svg.append(area);
    }

    const line = document.createElementNS("http://www.w3.org/2000/svg", "path");
    line.setAttribute("d", path);
    line.setAttribute("fill", "none");
    line.setAttribute("stroke", colour);
    line.setAttribute("stroke-width", "2");
    line.setAttribute("stroke-dasharray", dashes);
    line.setAttribute("stroke-linejoin", "round");
    svg.append(line);
  });
}
