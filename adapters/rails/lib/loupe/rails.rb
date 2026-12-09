# frozen_string_literal: true

require_relative "rails/manifest_builder"
require_relative "rails/engine"

module Loupe
  module Rails
    class << self
      attr_accessor :enabled

      def enabled?
        return @enabled unless @enabled.nil?

        defined?(::Rails) && (::Rails.env.development? || ::Rails.env.test?)
      end
    end
  end
end
