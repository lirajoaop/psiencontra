import { Geist } from "next/font/google";
import { connection } from "next/server";
import "./globals.css";
import ThemeProvider from "@/components/ThemeProvider";
import AuthProvider from "@/components/AuthProvider";

const geistSans = Geist({
  variable: "--font-geist-sans",
  subsets: ["latin"],
});

export const metadata = {
  title: "PsiEncontra - Descubra sua abordagem em Psicologia",
  description: "Use IA para descobrir qual abordagem teórica e campo de atuação da Psicologia mais combinam com você.",
};

export default async function RootLayout({ children }) {
  // Renders every page per request so scripts carry the CSP nonce.
  await connection();

  return (
    <html lang="pt-BR" className={`${geistSans.variable} h-full antialiased`} suppressHydrationWarning>
      <body className="min-h-full flex flex-col">
        <ThemeProvider>
          <AuthProvider>{children}</AuthProvider>
        </ThemeProvider>
      </body>
    </html>
  );
}
