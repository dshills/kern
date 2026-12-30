import { guides } from "../guides";
export function GET({ site }) {
  const paths = [
    "/",
    "/nightline.html",
    "/knot.html",
    ...Object.keys(guides).map((name) => {
      return name === "INDEX" ? "/docs/" : "/docs/" + name + "/";
    }),
  ];
  return new Response(
    '<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">' +
      paths
        .map((path) => "<url><loc>" + new URL(path, site) + "</loc></url>")
        .join("\n") +
      "</urlset>",
    { headers: { "Content-Type": "application/xml" } },
  );
}
