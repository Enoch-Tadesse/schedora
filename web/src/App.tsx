import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter, Route, Routes } from "react-router-dom";

const queryClient = new QueryClient();

function HomeRoute() {
  return (
    <main>
      <h1>Schedora</h1>
    </main>
  );
}

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <Routes>
          <Route path="*" element={<HomeRoute />} />
        </Routes>
      </BrowserRouter>
    </QueryClientProvider>
  );
}
