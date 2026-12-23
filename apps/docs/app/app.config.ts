export default defineAppConfig({
  /*
   * Off, deliberately. The layer builds its "Edit this page" link as
   * <repo>/edit/<branch>/content/<file>, and the guides are not in content/.
   * The site's own links (DocsAsideRightBottom, AppHeaderCTA) know where they are.
   */
  github: false,

  header: {
    title: "Baraza",
  },

  seo: {
    title: "Baraza documentation",
    description:
      "Using, hosting and building on Baraza: chat, projects, a directory and calls for any community, on a server it runs itself.",
  },

  toc: {
    title: "On this page",
  },

  ui: {
    colors: {
      // The application's own accent: oklch(0.53 0.16 269) is Tailwind's indigo.
      primary: "indigo",
      neutral: "zinc",
    },
  },
});
