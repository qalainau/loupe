# frozen_string_literal: true

require "digest"
require "json"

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
            rules = form_rules(r)
            route = {
              discover_form: true,
              name: path_to_name(spec),
              path: spec,
              kind: spec == "/" ? "dashboard" : "page",
              hash: hash_route(r, rules)
            }
            route[:form_rules] = rules unless rules.empty?
            routes << route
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

      # Resourceful new/edit routes use the controller's conventional model.
      # Conditional and application-specific validators require runtime evidence.
      def form_rules(route)
        return {} unless %w[new edit].include?(route.defaults[:action].to_s)
        controller = route.defaults[:controller].to_s
        return {} unless controller.respond_to?(:classify)

        model = controller.classify.safe_constantize
        return {} unless model && model.respond_to?(:validators) && model.respond_to?(:model_name)

        result = {}
        model.validators.each do |validator|
          opts = validator.options
          next if (opts.keys & %i[if unless on except_on]).any?

          rules = case validator.kind
                  when :presence then opts[:allow_blank] || opts[:allow_nil] ? [] : ["required"]
                  when :length
                    { minimum: "minlength", maximum: "maxlength" }.filter_map { |k, v| "#{v}:#{opts[k]}" if opts[k].is_a?(Numeric) }
                  when :numericality
                    [opts[:only_integer] ? "integer" : "numeric"] + { greater_than_or_equal_to: "min", less_than_or_equal_to: "max" }.filter_map { |k, v| "#{v}:#{opts[k]}" if opts[k].is_a?(Numeric) }
                  else []
                  end
          next if rules.empty?
          validator.attributes.each { |attr| (result["#{model.model_name.param_key}.#{attr}"] ||= []).concat(rules) }
        end
        result
      end

      def hash_route(route, rules)
        ctrl = route.defaults[:controller].to_s
        act = route.defaults[:action].to_s
        digest = Digest::SHA256.new
        digest.update("#{ctrl}##{act}")
        digest.update(JSON.generate(rules)) unless rules.empty?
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
