# frozen_string_literal: true

require "digest"

module Loupe
  module Rails
    class ManifestBuilder
      SKIP_PREFIXES = %w[
        /_loupe
        /rails/
        /assets
        /cable
        /up
        /sidekiq
        /letter_opener
      ].freeze

      def initialize(app = nil)
        @app = app || (defined?(::Rails) ? ::Rails.application : nil)
      end

      def build
        routes = []
        seen = {}

        if @app
          @app.routes.routes.each do |r|
            next unless get_route?(r)

            spec = r.path.spec.to_s.sub(/\(\.:format\)\z/, "")
            next if spec.empty? || spec.include?(":") || spec.include?("*")
            next if skip?(spec) || seen[spec]

            seen[spec] = true
            routes << {
              name: path_to_name(spec),
              path: spec,
              kind: spec == "/" ? "dashboard" : "page",
              hash: hash_route(r)
            }
          end
        end

        {
          version: "1",
          framework: "rails",
          prefix: "/",
          routes: routes
        }
      end

      private

      def get_route?(route)
        verb = route.verb.to_s
        verb.empty? || verb.include?("GET")
      end

      def skip?(path)
        SKIP_PREFIXES.any? { |p| path == p.chomp("/") || path.start_with?(p) }
      end

      def hash_route(route)
        ctrl = route.defaults[:controller].to_s
        act = route.defaults[:action].to_s
        digest = Digest::SHA256.new
        digest.update("#{ctrl}##{act}")
        if @app && !ctrl.empty?
          file = @app.root.join("app", "controllers", "#{ctrl}_controller.rb")
          digest.file(file.to_s) if File.file?(file)
        end
        digest.hexdigest[0, 16]
      end

      def path_to_name(path)
        trimmed = path.gsub(%r{\A/+|/+\z}, "")
        return "home" if trimmed.empty?

        trimmed.gsub(/[^a-zA-Z0-9_-]+/, "-").gsub(/\A-+|-+\z/, "")
      end
    end
  end
end
