# frozen_string_literal: true

require "minitest/autorun"
require "pathname"
require "tmpdir"
require_relative "../lib/loupe/rails"

class ManifestBuilderTest < Minitest::Test
  FakePath = Struct.new(:spec)
  FakeRoute = Struct.new(:verb, :path, :defaults)
  FakeRoutes = Struct.new(:routes)
  FakeApp = Struct.new(:routes, :root)

  def test_builds_manifest_filters_routes_and_hashes_controllers
    Dir.mktmpdir do |dir|
      root = Pathname.new(dir)
      ctrl_dir = root.join("app", "controllers")
      ctrl_dir.mkpath
      ctrl_file = ctrl_dir.join("orders_controller.rb")
      ctrl_file.write("class OrdersController; def index; end; end\n")

      routes = FakeRoutes.new([
        FakeRoute.new("GET", FakePath.new("/"), { controller: "home", action: "index" }),
        FakeRoute.new("GET", FakePath.new("/orders(.:format)"), { controller: "orders", action: "index" }),
        FakeRoute.new("POST", FakePath.new("/orders(.:format)"), { controller: "orders", action: "create" }),
        FakeRoute.new("GET", FakePath.new("/orders/:id(.:format)"), { controller: "orders", action: "show" }),
        FakeRoute.new("GET", FakePath.new("/rails/info/routes"), { controller: "rails/info", action: "routes" }),
        FakeRoute.new("GET", FakePath.new("/up"), { controller: "rails/health", action: "show" })
      ])
      app = FakeApp.new(routes, root)

      m1 = Loupe::Rails::ManifestBuilder.new(app).build
      assert_equal "1", m1[:version]
      assert_equal "rails", m1[:framework]
      assert_equal ["/", "/orders"], m1[:routes].map { |r| r[:path] }
      assert_equal 16, m1[:routes][1][:hash].length

      ctrl_file.write("class OrdersController; def index; @orders = []; end; end\n")
      m2 = Loupe::Rails::ManifestBuilder.new(app).build
      refute_equal m1[:routes][1][:hash], m2[:routes][1][:hash]
    end
  end
end
