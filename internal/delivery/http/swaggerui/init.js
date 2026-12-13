// Swagger UI assets are copied from swagger-ui-dist by `npm --prefix web run gen:swagger`.
if (typeof window.SwaggerUIBundle === "function") {
  window.ui = window.SwaggerUIBundle({
    url: "openapi.yaml",
    dom_id: "#swagger-ui",
    deepLinking: true,
  });
} else {
  document.getElementById("swagger-ui").textContent =
    "Swagger UI assets are missing. Run npm --prefix web run gen:swagger, then rebuild. The raw contract is at openapi.yaml.";
}
