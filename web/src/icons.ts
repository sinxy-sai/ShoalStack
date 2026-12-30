const paths: Record<string, string> = {
  instances: "M3 3h18v7H3z M3 14h18v7H3z M6 6.5h1m-1 11h1M15 6.5h3m-3 11h3",
  image: "M3 4h18v16H3z M3 17l5-5 4 4 4-6 5 6 M9 8a1 1 0 1 1-2 0 1 1 0 1 1 2 0",
  disk: "M3 6C3 1 21 1 21 6S3 11 3 6M3 6v12c0 5 18 5 18 0V6M3 12c0 5 18 5 18 0",
  addresses: "M2 12h20M12 2a10 10 0 1 1 0 20 10 10 0 1 1 0-20M12 2q-9 10 0 20q9-10 0-20",
  groups: "M12 2 3 6v6c0 5 4 8 9 10 5-2 9-5 9-10V6z M8 12l3 3 5-6",
  network: "M9 2h6v6H9zM2 16h6v6H2zM16 16h6v6h-6zM12 8v4M5 16v-4h14v4",
  host: "M5 3h14v18H5z M8 7h8m-8 4h8m-8 6h1",
  project: "M2 6h7l2 2h11v12H2z M2 6V4h7l2 2h9v2",
  history: "M3 12a9 9 0 1 0 3-7L3 8m0-5v5h5m4-1v6l3 2",
  plus: "M12 4v16M4 12h16",
  close: "M5 5l14 14M5 19L19 5",
  reload: "M20 11a8 8 0 1 0-2 7M20 4v7h-7",
  search: "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0M15 15l6 6",
  cpu: "M5 5h14v14H5z M9 9h6v6H9z M9 2v3m6-3v3M9 19v3m6-3v3M2 9h3m-3 6h3m14-6h3m-3 6h3",
  ram: "M2 5h20v12H2z M5 17v3m5-3v3m4-3v3m5-3v3M7 9v4m5-4v4m5-4v4",
  logout: "M10 3H3v18h7m-1-9h12m-5-5 5 5-5 5",
  menu: "M3 6h18M3 12h18M3 18h18",
  terminal: "M3 4h18v16H3zM7 9l3 3-3 3m6 0h4",
  play: "M6 3v18l14-9z",
  pause: "M8 4v16m8-16v16",
  more: "M5 12h.5m6.5 0h.5m6.5 0h.5",
  power: "M12 2v10M6 6a9 9 0 1 0 12 0",
  user: "M16 7a4 4 0 1 1-8 0 4 4 0 1 1 8 0 M4 21a8 7 0 0 1 16 0",
};
export function icon(name: string): string {
  return '<svg aria-hidden="true" viewBox="0 0 24 24"><path d="' + paths[name] + '"/></svg>';
}
