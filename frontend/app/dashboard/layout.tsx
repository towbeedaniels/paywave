"use client";

import { usePathname, useRouter } from "next/navigation";
import Link from "next/link";
import { Suspense, useState } from "react";
import { clearApiKey } from "@/lib/auth";

const baseNav = [
  { href: "/dashboard", label: "Overview", icon: "💳" },
  { href: "/dashboard/transactions", label: "Transactions", icon: "📋" },
  { href: "/dashboard/charges/new", label: "Create Charge", icon: "➕" },
  { href: "/dashboard/webhooks", label: "Webhooks", icon: "🔗" },
  { href: "/dashboard/settings", label: "Settings", icon: "⚙️" },
];

const demoNav = [
  { href: "/dashboard/webhooks/demo", label: "Receiver Demo", icon: "📥" },
  { href: "/dashboard/demo/simulator", label: "Bank Simulator", icon: "🧪" },
];

export default function DashboardLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  return (
    <Suspense fallback={<div className="h-screen bg-zinc-50 dark:bg-zinc-900" />}>
      <DashboardShell>{children}</DashboardShell>
    </Suspense>
  );
}

function DashboardShell({ children }: Readonly<{ children: React.ReactNode }>) {
  const pathname = usePathname();
  const router = useRouter();
  const [collapsed, setCollapsed] = useState(false);
  const demoTools = process.env.NEXT_PUBLIC_DEMO_TOOLS === "1";
  const nav = demoTools ? [...baseNav, ...demoNav] : baseNav;
  const isActive = (href: string) =>
    href === "/dashboard" ? pathname === href : pathname === href || (pathname?.startsWith(href + "/") ?? false);

  const handleLogout = () => {
    clearApiKey();
    router.replace("/");
  };

  return (
    <div className="flex h-screen">
      <aside
        className={`fixed inset-y-0 left-0 z-20 w-64 bg-zinc-900 text-white transform transition-transform duration-300 ${collapsed ? "-translate-x-full" : "translate-x-0"} xl:relative xl:translate-x-0 shadow-xl`}
      >
        <div className="flex items-center justify-between h-16 px-6 border-b border-zinc-800">
          <span className="font-semibold text-xl tracking-tight">Paywave</span>
          <button
            onClick={() => setCollapsed(!collapsed)}
            className="xl:hidden p-1 text-zinc-400 hover:text-white"
            aria-label="Toggle sidebar"
          >
            {collapsed ? "▶" : "◀"}
          </button>
        </div>

        <nav className="px-4 space-y-1">
          {nav.map((item) => (
            <Link
              key={item.href}
              href={item.href}
              className={`flex items-center gap-3 px-4 py-2.5 rounded-lg text-sm font-medium transition-colors ${
                isActive(item.href)
                  ? "bg-blue-600 text-white"
                  : "text-zinc-300 hover:bg-zinc-800 hover:text-white"
              }`}
            >
              <span className="text-lg">{item.icon}</span>
              {item.label}
            </Link>
          ))}
        </nav>

        <div className="absolute bottom-0 w-full p-4 border-t border-zinc-800">
          <button
            onClick={handleLogout}
            className="flex items-center gap-3 w-full px-4 py-2.5 rounded-lg text-sm font-medium text-red-400 hover:bg-red-900/30 transition-colors"
          >
            <span className="text-lg">🚪</span>
            Sign out
          </button>
        </div>
      </aside>

      {/* Overlay for mobile sidebar */}
      {!collapsed && (
        <div
          className="fixed inset-0 z-10 bg-black/50 xl:hidden"
          onClick={() => setCollapsed(true)}
        />
      )}

      <div className={`flex flex-col w-full ${
        collapsed ? "xl:w-full" : "xl:pl-64"
      }`}>
        <header className="h-16 border-b border-zinc-200 dark:border-zinc-800 bg-white dark:bg-zinc-800 flex items-center justify-between px-6 sticky top-0 z-10">
          <div className="flex items-center gap-3">
            <span className="text-lg font-medium text-zinc-900 dark:text-white">
              Paywave Dashboard
            </span>
          </div>
          <div className="flex items-center gap-3">
            <span className="hidden xl:block text-xs text-zinc-500 uppercase tracking-wider font-semibold">
              Merchant Dashboard
            </span>
          </div>
        </header>

        <main className="flex-1 overflow-y-auto p-6 xl:p-8">{children}</main>
      </div>
    </div>
  );
}
