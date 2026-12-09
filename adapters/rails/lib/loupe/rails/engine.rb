# frozen_string_literal: true

require "json"

module Loupe
  module Rails
    if defined?(::Rails::Engine)
      class Engine < ::Rails::Engine
        isolate_namespace Loupe::Rails

        routes.draw do
          get "/manifest.json", to: lambda { |_env|
            unless Loupe::Rails.enabled?
              return [404, { "content-type" => "text/plain" }, ["Not Found"]]
            end

            body = JSON.generate(ManifestBuilder.new.build)
            [200, { "content-type" => "application/json; charset=utf-8" }, [body]]
          }
        end
      end
    end
  end
end
